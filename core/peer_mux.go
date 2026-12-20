package core

import (
	"context"
	"crypto/hmac"
	"encoding/binary"
	"errors"
	"github.com/apernet/quic-go"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

const (
	muxControl           byte = 1
	muxSession           byte = 2
	maxSessionHandshakes      = 64
	maxSessionStreams         = maxTCPSessions + maxPeerChannels + maxSessionHandshakes + 1
)

var muxMagic = [4]byte{'H', 'M', 'X', 1}

type muxHello struct {
	PairCacheVersion   string `json:"pair_cache_version,omitempty"`
	PairCacheOwner     string `json:"pair_cache_owner,omitempty"`
	AuthProof          string `json:"auth_proof,omitempty"`
	CoreVersion        string `json:"core_version"`
	WorkerVersion      string `json:"worker_version,omitempty"`
	PeerRelayVersion   string `json:"peer_relay_version,omitempty"`
	Profile            string `json:"profile"`
	TransportID        string `json:"transport_id"`
	Generation         uint64 `json:"transport_generation,string"`
	LocalRuntime       string `json:"local_runtime"`
	RemoteRuntime      string `json:"remote_runtime"`
	Version            int    `json:"session_version"`
	LocalRelayProtocol string `json:"local_relay_protocol,omitempty"`
	// RelayProtocol keeps the handshake compatible with peers predating the
	// explicit local_relay_protocol name.
	RelayProtocol string `json:"relay_protocol,omitempty"`
	Voice         bool   `json:"voice,omitempty"`
	VoiceVersion  int    `json:"voice_version,omitempty"`
	LiveConfig    bool   `json:"live_config,omitempty"`
	QUICStats     bool   `json:"quic_stats,omitempty"`
	// Telemetry only: the endpoint observed on this authenticated connection.
	ObservedAddress string `json:"observed_address,omitempty"`
}
type mappingControl struct {
	Type          string            `json:"type"`
	Channel       uint32            `json:"channel_id"`
	Key           string            `json:"map_key"`
	MappingID     string            `json:"mapping_id"`
	Protocol      string            `json:"protocol"`
	Status        string            `json:"status,omitempty"`
	SendLoss      *SendLossSnapshot `json:"send_loss,omitempty"`
	MappingToken  string            `json:"mapping_token,omitempty"`
	Voice         bool              `json:"voice,omitempty"`
	VoiceRevision uint64            `json:"voice_revision,string,omitempty"`
	VoiceGroup    string            `json:"voice_group,omitempty"`
	VoiceServer   string            `json:"voice_server,omitempty"`
}
type receivedPacket struct {
	id   sessionID
	data []byte
}
type muxPeer struct {
	roomEnabled          bool
	roomMu               sync.Mutex
	roomPending          map[string]roomFrame
	roomOrder            []string
	roomBytes            int
	roomNotify           chan struct{}
	roomReceiving        atomic.Bool
	peerRelay            bool
	peerRelaySend        chan []byte
	owner                *icePeer
	conn                 *quic.Conn
	ctx                  context.Context
	cancel               context.CancelFunc
	control              *quic.Stream
	controlMu            sync.Mutex
	mu                   sync.Mutex
	channels             map[uint32]*muxChannel
	byMapping            map[string]*muxChannel
	nextChannel          uint32
	lastRemote           uint32
	closing              bool
	workers              sync.WaitGroup
	streamSlots          chan struct{}
	queuedBytes          atomic.Int64
	dropped              atomic.Uint64
	sendLoss             *quicPacketLoss
	metrics              quicChannelMetrics
	statsEnabled         bool
	observedLocalAddress string
	peerCacheOwner       string
	ready                iceSignalMessage
	voiceEnabled         atomic.Bool
	liveConfig           bool
	voiceRevision        atomic.Uint64
	voiceSyncMu          sync.Mutex
	voiceSentRevision    uint64
	voiceSentEnabled     bool
	voiceRemoteRevision  uint64
	voiceRemoteEnabled   bool
	voiceRemoteGroup     string
	voiceRemoteServer    string
	voiceSend            chan voiceSendRequest
	voiceDatagrams       chan []byte
	voiceFeedback        chan []byte
}
type muxChannel struct {
	peer      *muxPeer
	id        uint32
	mapping   peerMappingRecord
	ctx       context.Context
	cancel    context.CancelFunc
	ack       chan error
	packets   chan receivedPacket
	closeOnce sync.Once
	ready     atomic.Bool
}

func validRelayProtocol(protocol string) bool {
	return protocol == "" || protocol == "udp" || protocol == "tcp" || protocol == "tls"
}

func writeMuxPrefix(stream *quic.Stream, kind byte, id uint32) error {
	var b [9]byte
	copy(b[:4], muxMagic[:])
	b[4] = kind
	binary.BigEndian.PutUint32(b[5:], id)
	return writeFull(stream, b[:])
}
func readMuxPrefix(stream *quic.Stream) (byte, uint32, error) {
	var b [9]byte
	if _, e := io.ReadFull(stream, b[:]); e != nil {
		return 0, 0, e
	}
	if string(b[:4]) != string(muxMagic[:]) {
		return 0, 0, errors.New("invalid mux envelope")
	}
	return b[4], binary.BigEndian.Uint32(b[5:]), nil
}

func newMuxPeer(ctx context.Context, owner *icePeer, conn *quic.Conn, ready iceSignalMessage) (*muxPeer, error) {
	return newMuxPeerPrepared(ctx, owner, conn, ready, nil, time.Time{})
}

// A shared fixed listener has already read the first hello to select its owner.
func newMuxPeerPrepared(ctx context.Context, owner *icePeer, conn *quic.Conn, ready iceSignalMessage, incoming *fixedIncoming, deadline time.Time) (*muxPeer, error) {
	loss := useBBR(conn)
	ctx, cancel := context.WithCancel(ctx)
	// A connection may later switch from game-only to MC world voice; reserve
	// bounded space for multiple speakers without replacing live channels.
	p := &muxPeer{owner: owner, conn: conn, ctx: ctx, cancel: cancel, channels: map[uint32]*muxChannel{}, byMapping: map[string]*muxChannel{}, streamSlots: make(chan struct{}, maxSessionHandshakes), ready: ready, voiceDatagrams: make(chan []byte, voiceJitterLimit*voicePeerLimit), voiceFeedback: make(chan []byte, voicePeerLimit*2), voiceSend: make(chan voiceSendRequest, 8)}
	p.sendLoss = loss
	owner.mu.Lock()
	localRelayProtocol := owner.stats.LocalRelayProtocol
	if localRelayProtocol == "" {
		// A host may have populated only the compatibility field.
		localRelayProtocol = owner.stats.RelayProtocol
	}
	owner.mu.Unlock()
	initiator := ready.InitiatorID == owner.coordinator.deviceID()
	p.nextChannel = 2
	if initiator {
		p.nextChannel = 1
	}
	hsCtx, stop := context.WithTimeout(ctx, sessionHandshakeTimeout)
	defer stop()
	if !deadline.IsZero() {
		var stopDeadline context.CancelFunc
		hsCtx, stopDeadline = context.WithDeadline(hsCtx, deadline)
		defer stopDeadline()
	}
	var stream *quic.Stream
	var err error
	if incoming != nil {
		stream = incoming.stream
	} else if initiator {
		stream, err = conn.OpenStreamSync(hsCtx)
	} else {
		stream, err = conn.AcceptStream(hsCtx)
	}
	if err != nil {
		cancel()
		return nil, err
	}
	p.control = stream
	ioDeadline, _ := hsCtx.Deadline()
	_ = stream.SetDeadline(ioDeadline)
	stopIO := context.AfterFunc(hsCtx, func() { stream.CancelRead(0); stream.CancelWrite(0) })
	defer stopIO()
	hello := muxHello{Profile: ready.Profile, TransportID: ready.TransportID, Generation: ready.TransportGeneration, LocalRuntime: owner.coordinator.runtimeID, RemoteRuntime: ready.PeerRuntimeID, Version: sessionProtocol, LocalRelayProtocol: localRelayProtocol, RelayProtocol: localRelayProtocol, Voice: ready.Voice, VoiceVersion: voiceProtocolVersion}
	hello.QUICStats = true
	hello.CoreVersion = CoreVersion
	if room := owner.coordinator.room; room != nil {
		room.mu.Lock()
		hello.WorkerVersion = room.workerVersion
		room.mu.Unlock()
	}
	hello.PeerRelayVersion = peerRelayVersion
	hello.LiveConfig = true
	hello.ObservedAddress = conn.RemoteAddr().String()
	if ready.PairCache.valid() {
		hello.PairCacheVersion, hello.PairCacheOwner = pairCacheVersion, pairOwner(owner.coordinator.cacheIdentity.Load())
	}
	if owner.coordinator.auth != nil {
		hello.AuthProof, err = owner.coordinator.auth.connectionProof(ready, conn.ConnectionState().TLS, owner.coordinator.deviceID())
		if err != nil {
			cancel()
			return nil, err
		}
	}
	var remote muxHello
	if initiator {
		err = writeMuxPrefix(stream, muxControl, 0)
		if err == nil {
			err = writeSessionJSON(stream, hello)
		}
		if err == nil {
			err = readSessionJSON(stream, &remote)
		}
	} else if incoming != nil {
		remote = incoming.hello
	} else {
		kind, id, e := readMuxPrefix(stream)
		err = e
		if err == nil && (kind != muxControl || id != 0) {
			err = errors.New("first stream is not transport control")
		}
		if err == nil {
			err = readSessionJSON(stream, &remote)
		}
	}
	remoteRelayProtocol := remote.LocalRelayProtocol
	if err == nil && owner.coordinator.auth != nil {
		expected, proofErr := owner.coordinator.auth.connectionProof(ready, conn.ConnectionState().TLS, ready.PeerDevice)
		if proofErr != nil || !hmac.Equal([]byte(expected), []byte(remote.AuthProof)) {
			err = &Fault{Code: "peer_identity_mismatch", Message: "QUIC 连接与 PAKE 认证结果不一致"}
		}
	}
	if remoteRelayProtocol == "" {
		remoteRelayProtocol = remote.RelayProtocol
	}
	if err == nil && remote.LocalRelayProtocol != "" && remote.RelayProtocol != "" && remote.LocalRelayProtocol != remote.RelayProtocol {
		err = &Fault{Code: "protocol_mismatch", Message: "对端本机中继接入类型字段不一致"}
	}
	if err == nil && (remote.Profile != ready.Profile || remote.TransportID != ready.TransportID || remote.Generation != ready.TransportGeneration || remote.LocalRuntime != ready.PeerRuntimeID || remote.RemoteRuntime != owner.coordinator.runtimeID || remote.Version != sessionProtocol || !validRelayProtocol(remoteRelayProtocol)) {
		err = &Fault{Code: "protocol_mismatch", Message: "对端传输身份或协议与信令不一致"}
	}
	p.liveConfig = ready.LiveConfig && remote.LiveConfig
	if err == nil && ready.LiveConfig && (!remote.LiveConfig || remote.VoiceVersion != voiceProtocolVersion) {
		err = &Fault{Code: "protocol_mismatch", Message: "对端不支持已协商的在线配置协议"}
	}
	if err == nil && ready.PeerCoreVersion != "" && remote.CoreVersion != ready.PeerCoreVersion {
		err = &Fault{Code: "protocol_mismatch", Message: "对端软件版本与信令声明不一致"}
	}
	if err == nil && !p.liveConfig && ready.Voice && (!remote.Voice || remote.VoiceVersion != voiceProtocolVersion) {
		err = &Fault{Code: "protocol_mismatch", Message: "对端语音协议版本不兼容"}
	}
	if err == nil && !p.liveConfig && !ready.Voice && remote.Voice {
		err = &Fault{Code: "protocol_mismatch", Message: "未授权的语音数据面"}
	}
	if err == nil {
		owner.mu.Lock()
		owner.stats.RemoteRelayProtocol = remoteRelayProtocol
		owner.mu.Unlock()
	}
	if err == nil && !initiator {
		err = writeSessionJSON(stream, hello)
	}
	if err != nil {
		cancel()
		stream.CancelRead(0)
		stream.CancelWrite(0)
		return nil, err
	}
	_ = stream.SetDeadline(time.Time{})
	// Publish only after transport identity and the complete hello exchange
	// succeed. NAT punching validates the optional address before using it.
	p.observedLocalAddress = remote.ObservedAddress
	if remote.PairCacheVersion == pairCacheVersion && validPairOwner(remote.PairCacheOwner) {
		p.peerCacheOwner = remote.PairCacheOwner
	}
	p.statsEnabled = remote.QUICStats
	p.peerRelay = remote.PeerRelayVersion == peerRelayVersion
	p.peerRelaySend = make(chan []byte, 64)
	p.voiceEnabled.Store(ready.Voice && !p.liveConfig)
	p.metrics.startBandwidth(time.Now(), conn.ConnectionStats())
	if owner.coordinator.room != nil && owner.coordinator.room.enabled() && modernSoftware(remote.CoreVersion) && modernSoftware(remote.WorkerVersion) {
		p.roomEnabled = true
		p.roomPending = map[string]roomFrame{}
		p.roomNotify = make(chan struct{}, 1)
		p.spawn(p.writeRoom)
	}
	p.spawn(p.readControl)
	p.spawn(p.readStreams)
	p.spawn(p.readDatagrams)
	p.spawn(p.writePeerRelay)
	p.spawn(p.sampleBandwidth)
	p.spawn(p.writeVoice)
	if p.statsEnabled {
		p.spawn(p.reportQUICStats)
	}
	return p, nil
}
func (p *muxPeer) spawn(fn func()) {
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return
	}
	p.workers.Add(1)
	p.mu.Unlock()
	go func() { defer p.workers.Done(); fn() }()
}
func (p *muxPeer) stop() {
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		return
	}
	p.closing = true
	list := make([]*muxChannel, 0, len(p.channels))
	for _, c := range p.channels {
		list = append(list, c)
	}
	p.mu.Unlock()
	// Cancellation may immediately close a platform-bound UDP socket.
	// Deliver the close before waking the transport's cleanup goroutine.
	_ = p.conn.CloseWithError(0, "peer path replaced")
	p.control.CancelRead(0)
	p.control.CancelWrite(0)
	p.cancel()
	if p.roomEnabled {
		p.owner.coordinator.room.detach(p)
	}
	for _, c := range list {
		c.close(false)
	}
}
func (p *muxPeer) close() {
	p.stop()
	p.workers.Wait()
	if voice := p.owner.coordinator.voiceRuntimePtr(); voice != nil {
		voice.unbindPeer(p.ready.PeerDevice, p)
	}
}
func (p *muxPeer) writeControl(m mappingControl) error {
	p.controlMu.Lock()
	defer p.controlMu.Unlock()
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	_ = p.control.SetWriteDeadline(time.Now().Add(sessionHandshakeTimeout))
	return writeSessionJSON(p.control, m)
}
func (p *muxPeer) mapping(id string) (peerMappingRecord, bool) { return p.owner.mapping(id) }
func (p *muxPeer) channel(record peerMappingRecord, id uint32) *muxChannel {
	ctx, cancel := context.WithCancel(p.ctx)
	return &muxChannel{peer: p, id: id, mapping: record, ctx: ctx, cancel: cancel, ack: make(chan error, 1), packets: make(chan receivedPacket, 8)}
}
func (p *muxPeer) readControl() {
	defer p.stop()
	for {
		var m mappingControl
		if readSessionJSON(p.control, &m) != nil {
			return
		}
		switch m.Type {
		case "VOICE_STATE":
			if !p.liveConfig || m.VoiceRevision == 0 {
				return
			}
			p.voiceSyncMu.Lock()
			if m.VoiceRevision >= p.voiceRemoteRevision {
				p.voiceRemoteRevision, p.voiceRemoteEnabled = m.VoiceRevision, m.Voice
				p.voiceRemoteGroup = m.VoiceGroup
				p.voiceRemoteServer = m.VoiceServer
			}
			p.voiceSyncMu.Unlock()
			p.syncVoice()
		case "QUIC_STATS":
			if p.statsEnabled {
				p.metrics.receiveLoss(time.Now(), m.SendLoss)
			}
		case "OPEN_MAPPING":
			record, ok := p.mapping(m.MappingID)
			valid := ok && record.Key == m.Key && record.Service.Protocol == m.Protocol && record.Provider == p.owner.coordinator.deviceID() && record.Consumer == p.ready.PeerDevice && p.owner.allowNew()
			if p.liveConfig && m.MappingToken != mappingToken(record) {
				valid = false
			}
			p.mu.Lock()
			parity := (p.nextChannel + 1) % 2
			if m.Channel == 0 || m.Channel%2 != parity || m.Channel <= p.lastRemote || len(p.channels) >= maxPeerChannels {
				valid = false
			}
			if m.Channel > p.lastRemote {
				p.lastRemote = m.Channel
			}
			status := "mapping_not_authorized"
			var replaced *muxChannel
			if valid {
				if old := p.byMapping[record.ID]; old != nil {
					replaced = old
					old.cancel()
					delete(p.channels, old.id)
				}
				c := p.channel(record, m.Channel)
				c.ready.Store(true)
				p.channels[m.Channel] = c
				p.byMapping[record.ID] = c
				status = "ok"
			}
			p.mu.Unlock()
			if replaced != nil {
				replaced.close(false)
			}
			if valid {
				p.owner.emitMapping(m.MappingID, "active", m.Protocol)
			}
			if p.writeControl(mappingControl{Type: "MAPPING_ACK", Channel: m.Channel, Key: m.Key, MappingID: m.MappingID, Protocol: m.Protocol, MappingToken: m.MappingToken, Status: status}) != nil {
				return
			}
		case "MAPPING_ACK":
			p.mu.Lock()
			c := p.channels[m.Channel]
			p.mu.Unlock()
			if c == nil {
				continue // a live edit can retire a channel before its ACK arrives
			}
			if c.mapping.Key != m.Key || c.mapping.ID != m.MappingID || c.mapping.Service.Protocol != m.Protocol || (p.liveConfig && m.MappingToken != mappingToken(c.mapping)) {
				return
			}
			var err error
			if m.Status != "ok" {
				err = errors.New(m.Status)
			}
			select {
			case c.ack <- err:
			default:
			}
		case "CLOSE_MAPPING":
			p.mu.Lock()
			c := p.channels[m.Channel]
			p.mu.Unlock()
			if c != nil {
				c.close(false)
			}
		default:
			return
		}
	}
}

func (p *muxPeer) syncMappings() {
	if p.owner.parallelParent.Load() != nil && !p.owner.selectedMux(p) {
		return
	}
	p.syncVoice()
	p.mu.Lock()
	list := make([]*muxChannel, 0, len(p.channels))
	for _, c := range p.channels {
		list = append(list, c)
	}
	p.mu.Unlock()
	for _, c := range list {
		record, ok := p.mapping(c.mapping.ID)
		if !ok || record != c.mapping {
			c.close(true)
		}
	}
	for _, record := range p.owner.records() {
		if record.Consumer != p.owner.coordinator.deviceID() || !p.owner.coordinator.allowed(record) || !p.owner.allowNew() {
			continue
		}
		p.mu.Lock()
		if p.closing || p.byMapping[record.ID] != nil || len(p.channels) >= maxPeerChannels || p.nextChannel > ^uint32(0)-2 {
			p.mu.Unlock()
			continue
		}
		c := p.channel(record, p.nextChannel)
		p.nextChannel += 2
		p.channels[c.id] = c
		p.byMapping[record.ID] = c
		p.mu.Unlock()
		p.spawn(func() { p.openMapping(c) })
	}
}
func (p *muxPeer) openMapping(c *muxChannel) {
	record := c.mapping
	defer c.close(true)
	message := mappingControl{Type: "OPEN_MAPPING", Channel: c.id, Key: record.Key, MappingID: record.ID, Protocol: record.Service.Protocol}
	if p.liveConfig {
		message.MappingToken = mappingToken(record)
	}
	if e := p.writeControl(message); e != nil {
		return
	}
	timer := time.NewTimer(sessionHandshakeTimeout)
	defer timer.Stop()
	select {
	case <-c.ctx.Done():
		return
	case <-timer.C:
		return
	case err := <-c.ack:
		if err != nil {
			return
		}
	}
	if !p.owner.allowNew() || !p.owner.authorized(record) {
		return
	}
	t := tunnel{id: record.ID, protocol: record.Service.Protocol, expose: record.Expose, peer: p.ready.PeerDevice}
	client, err := p.owner.coordinator.sessions.consumerAuthorized(t, p.ready.PeerFingerprint, func() bool {
		return c.ctx.Err() == nil && p.owner.authorized(record)
	})
	if err != nil {
		if c.ctx.Err() == nil && p.owner.authorized(record) {
			p.owner.mappingError(record.ID, err)
		}
		return
	}
	activation := p.owner.activationMutex()
	activation.Lock()
	if !p.owner.selectedMux(p) {
		activation.Unlock()
		return
	}
	transport, err := client.bind(c.ctx, c)
	activation.Unlock()
	if err != nil {
		return
	}
	defer client.unbind(transport)
	ready := func() {
		c.ready.Store(true)
		p.owner.emitMapping(record.ID, "active", record.Service.Protocol)
	}
	if record.Service.Protocol == "udp" {
		client.serveUDPWithReady(transport, ready)
	} else {
		ready()
		<-transport.ctx.Done()
	}
}
func (p *muxPeer) readStreams() {
	for {
		stream, err := p.conn.AcceptStream(p.ctx)
		if err != nil {
			return
		}
		select {
		case p.streamSlots <- struct{}{}:
			p.spawn(func() {
				release := sync.OnceFunc(func() { <-p.streamSlots })
				defer release()
				p.serveStream(stream, release)
			})
		default:
			stream.CancelRead(1)
			stream.CancelWrite(1)
		}
	}
}
func (p *muxPeer) serveStream(stream *quic.Stream, admitted func()) {
	_ = stream.SetDeadline(time.Now().Add(sessionHandshakeTimeout))
	stop := context.AfterFunc(p.ctx, func() { stream.CancelRead(0); stream.CancelWrite(0) })
	defer stop()
	kind, id, err := readMuxPrefix(stream)
	if err == nil && kind == muxRoom && id == 0 && p.roomEnabled {
		admitted()
		p.readRoom(stream)
		return
	}
	if err != nil || kind != muxSession {
		stream.CancelRead(1)
		stream.CancelWrite(1)
		return
	}
	p.mu.Lock()
	channel := p.channels[id]
	p.mu.Unlock()
	if channel == nil || channel.ctx.Err() != nil || channel.mapping.Provider != p.owner.coordinator.deviceID() || !p.owner.authorized(channel.mapping) {
		stream.CancelRead(1)
		stream.CancelWrite(1)
		return
	}
	stopChannel := context.AfterFunc(channel.ctx, func() { stream.CancelRead(0); stream.CancelWrite(0) })
	defer stopChannel()
	r := channel.mapping
	facade := &sessionPeer{provide: map[string]Provide{r.ID: {ID: r.ID, Service: r.Service}}, sessions: p.owner.coordinator.sessions, emit: p.owner.coordinator.emit,
		peerFingerprints: map[peerMapping]string{{mappingID: r.ID, device: p.ready.PeerDevice}: p.ready.PeerFingerprint}}
	facade.handleProviderStream(channel.ctx, channel, stream, admitted)
}
func (p *muxPeer) readDatagrams() {
	var assembler udpReassembler
	for {
		data, err := p.conn.ReceiveDatagram(p.ctx)
		if err != nil {
			return
		}
		if p.receiveVoice(data) {
			continue
		}
		if p.receivePeerRelay(data) {
			continue
		}
		if len(data) < 4 {
			p.dropped.Add(1)
			continue
		}
		id := binary.BigEndian.Uint32(data[:4])
		p.mu.Lock()
		c := p.channels[id]
		p.mu.Unlock()
		if c == nil || c.ctx.Err() != nil || c.mapping.Service.Protocol != "udp" || !p.owner.authorized(c.mapping) {
			p.dropped.Add(1)
			continue
		}
		frame, err := parseUDPFragment(data[4:])
		if err != nil {
			p.dropped.Add(1)
			continue
		}
		frame.key.channel = id
		packet, complete, err := assembler.push(frame, time.Now())
		if err != nil {
			p.dropped.Add(1)
			continue
		}
		if !complete {
			continue
		}
		size := int64(len(packet))
		if p.queuedBytes.Add(size) > udpAssemblyBudget {
			p.queuedBytes.Add(-size)
			p.dropped.Add(1)
			continue
		}
		p.mu.Lock()
		if p.channels[id] != c || c.ctx.Err() != nil {
			p.queuedBytes.Add(-size)
		} else {
			select {
			case c.packets <- receivedPacket{frame.key.session, packet}:
			default:
				p.queuedBytes.Add(-size)
				p.dropped.Add(1)
			}
		}
		p.mu.Unlock()
	}
}

// quic-go's DATAGRAM send blocks when its queue fills and has no context API.
// Voice activation uses the bounded queue in peer_live_config.go; closing the
// transport unblocks its single writer without tying it to a voice activation.
type voiceDatagramSender interface {
	SendDatagram([]byte) error
	CloseWithError(quic.ApplicationErrorCode, string) error
}

func (p *muxPeer) SendVoiceDatagram(ctx context.Context, data []byte) error {
	if !p.voiceEnabled.Load() {
		return errors.New("voice channel is not authorized")
	}
	packet, err := parseVoicePacket(data)
	if err != nil || packet.Kind != voiceKindMedia {
		if err != nil {
			return err
		}
		return errors.New("not a voice media packet")
	}
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	return p.enqueueVoice(ctx, data)
}

func (p *muxPeer) ReceiveVoiceDatagram(ctx context.Context) ([]byte, error) {
	if !p.voiceEnabled.Load() {
		return nil, errors.New("voice channel is not authorized")
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, p.ctx.Err()
	case data := <-p.voiceDatagrams:
		return data, nil
	}
}

func (p *muxPeer) SendVoiceFeedback(ctx context.Context, data []byte) error {
	if !p.voiceEnabled.Load() {
		return errors.New("voice channel is not authorized")
	}
	packet, err := parseVoicePacket(data)
	if err != nil || packet.Kind != voiceKindFeedback {
		if err != nil {
			return err
		}
		return errors.New("not a voice feedback packet")
	}
	if p.ctx.Err() != nil {
		return p.ctx.Err()
	}
	return p.enqueueVoice(ctx, data)
}

func (p *muxPeer) ReceiveVoiceFeedback(ctx context.Context) ([]byte, error) {
	if !p.voiceEnabled.Load() {
		return nil, errors.New("voice channel is not authorized")
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, p.ctx.Err()
	case data := <-p.voiceFeedback:
		return data, nil
	}
}

func (p *muxPeer) Context() context.Context                 { return p.ctx }
func (c *muxChannel) Context() context.Context              { return c.ctx }
func (c *muxChannel) ConnectionState() quic.ConnectionState { return c.peer.conn.ConnectionState() }
func (c *muxChannel) RemoteAddr() net.Addr                  { return c.peer.conn.RemoteAddr() }
func (c *muxChannel) LocalAddr() net.Addr                   { return c.peer.conn.LocalAddr() }
func (c *muxChannel) CloseWithError(quic.ApplicationErrorCode, string) error {
	c.close(true)
	return nil
}
func (c *muxChannel) close(notify bool) {
	c.closeOnce.Do(func() {
		c.cancel()
		p := c.peer
		p.mu.Lock()
		delete(p.channels, c.id)
		if p.byMapping[c.mapping.ID] == c {
			delete(p.byMapping, c.mapping.ID)
		}
		p.mu.Unlock()
		for {
			select {
			case v := <-c.packets:
				p.queuedBytes.Add(-int64(len(v.data)))
			default:
				goto drained
			}
		}
	drained:
		p.owner.stateChanged()
		if notify && p.ctx.Err() == nil {
			p.spawn(func() {
				_ = p.writeControl(mappingControl{Type: "CLOSE_MAPPING", Channel: c.id, Key: c.mapping.Key, MappingID: c.mapping.ID})
			})
		}
	})
}
func (c *muxChannel) OpenStreamSync(ctx context.Context) (*quic.Stream, error) {
	if c.ctx.Err() != nil {
		return nil, c.ctx.Err()
	}
	stream, err := c.peer.conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { stream.CancelRead(0); stream.CancelWrite(0) })
	defer stop()
	_ = stream.SetDeadline(time.Now().Add(sessionHandshakeTimeout))
	if err := writeMuxPrefix(stream, muxSession, c.id); err != nil {
		stream.CancelRead(0)
		stream.CancelWrite(0)
		return nil, err
	}
	return stream, nil
}
func (c *muxChannel) SendDatagram(data []byte) error {
	if c.ctx.Err() != nil {
		return c.ctx.Err()
	}
	wire := make([]byte, 4+len(data))
	binary.BigEndian.PutUint32(wire[:4], c.id)
	copy(wire[4:], data)
	err := c.peer.conn.SendDatagram(wire)
	var large *quic.DatagramTooLargeError
	if errors.As(err, &large) {
		return &quic.DatagramTooLargeError{MaxDatagramPayloadSize: large.MaxDatagramPayloadSize - 4}
	}
	return err
}
func (c *muxChannel) ReceiveDatagram(context.Context) ([]byte, error) {
	return nil, errors.New("multiplexed datagrams require the central dispatcher")
}
func (c *muxChannel) ReceiveSessionPacket(ctx context.Context) (sessionID, []byte, error) {
	select {
	case <-ctx.Done():
		return sessionID{}, nil, ctx.Err()
	case <-c.ctx.Done():
		return sessionID{}, nil, c.ctx.Err()
	case p := <-c.packets:
		c.peer.queuedBytes.Add(-int64(len(p.data)))
		return p.id, p.data, nil
	}
}
