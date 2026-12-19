package core

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/apernet/quic-go"
)

// A device-pair datagram path is independent of ICE or a concrete forwarder.
// Future backends must preserve PacketConn address/deadline semantics.
type deviceDatagramPath interface {
	net.PacketConn
	PeerAddr() net.Addr
}

const holeRegisterInterval = 10 * time.Second
const holeResponseTimeout = 15 * time.Second

type holeClientPath struct {
	conn                net.PacketConn
	remote              *net.UDPAddr
	readAuth, writeAuth *holeAuth
	side                int
	replay              holeReplay
	responseReplay      holeReplay
	writeMu             sync.Mutex
	activityMu          sync.Mutex
	lastResponse        time.Time
	observedAddress     string // protected by activityMu; telemetry only
	seq                 uint64
	writeBuffer         [holePacketSize]byte
	readBuffer          [holePacketSize]byte
}

func (p *holeClientPath) observedResponse() {
	p.activityMu.Lock()
	p.lastResponse = time.Now()
	p.activityMu.Unlock()
}

func (p *holeClientPath) responseAge(now time.Time) time.Duration {
	p.activityMu.Lock()
	last := p.lastResponse
	p.activityMu.Unlock()
	return now.Sub(last)
}

func (p *holeClientPath) localObservation() string {
	p.activityMu.Lock()
	defer p.activityMu.Unlock()
	return p.observedAddress
}

// The caller has verified the sender and MAC. Accept legacy empty ACKs too;
// invalid optional telemetry must not prevent a working path from connecting.
func (p *holeClientPath) acceptAck(b []byte) bool {
	if len(b) < holeHeader || len(b) > holeHeader+holeObservedMaxLen || b[4] != holeAck || int(b[5]) != p.side || !p.responseReplay.accept(binarySequence(b)) {
		return false
	}
	family := "IPv4"
	if p.remote.IP.To4() == nil {
		family = "IPv6"
	}
	observed := observedPathAddress(string(b[holeHeader:]), family)
	p.activityMu.Lock()
	p.lastResponse, p.observedAddress = time.Now(), observed
	p.activityMu.Unlock()
	return true
}

func (p *holeClientPath) valid(b []byte) bool {
	if p.readAuth.pake {
		return p.readAuth.validFor(b, p.side)
	}
	return p.readAuth.valid(b)
}

func (p *holeClientPath) send(kind byte, data []byte) (int, error) {
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if len(data) > holePacketSize-holeHeader {
		return 0, errors.New("Hole datagram too large")
	}
	b := p.writeBuffer[:holeHeader+len(data)]
	copy(b[holeHeader:], data)
	p.seq++
	p.writeAuth.sign(b, kind, p.side, p.seq)
	_, err := p.conn.WriteTo(b, p.remote)
	if err != nil {
		return 0, err
	}
	return len(data), nil
}
func (p *holeClientPath) ReadFrom(b []byte) (int, net.Addr, error) {
	for {
		n, a, err := p.conn.ReadFrom(p.readBuffer[:])
		if err != nil {
			return 0, nil, err
		}
		if a.String() != p.remote.String() {
			continue
		}
		packet := p.readBuffer[:n]
		if !p.valid(packet) {
			continue
		}
		switch packet[4] {
		case holeChallenge:
			if int(packet[5]) == p.side && n == holeHeader+16 && p.responseReplay.accept(binarySequence(packet)) {
				p.observedResponse()
				_, _ = p.send(holeConfirm, packet[holeHeader:])
			}
		case holeAck:
			p.acceptAck(packet)
		case holeData:
			if int(packet[5]) != p.side && p.replay.accept(binarySequence(packet)) {
				p.observedResponse()
				return copy(b, packet[holeHeader:]), p.remote, nil
			}
		}
	}
}
func binarySequence(b []byte) uint64 {
	return uint64(b[22])<<56 | uint64(b[23])<<48 | uint64(b[24])<<40 | uint64(b[25])<<32 | uint64(b[26])<<24 | uint64(b[27])<<16 | uint64(b[28])<<8 | uint64(b[29])
}
func (p *holeClientPath) WriteTo(b []byte, _ net.Addr) (int, error) { return p.send(holeData, b) }
func (p *holeClientPath) PeerAddr() net.Addr                        { return p.remote }
func (p *holeClientPath) LocalAddr() net.Addr                       { return p.conn.LocalAddr() }
func (p *holeClientPath) SetReadBuffer(n int) error                 { return holeReadBuffer(p.conn, n) }
func (p *holeClientPath) SetWriteBuffer(n int) error                { return holeWriteBuffer(p.conn, n) }
func (p *holeClientPath) SetDeadline(t time.Time) error             { return p.conn.SetDeadline(t) }
func (p *holeClientPath) SetReadDeadline(t time.Time) error         { return p.conn.SetReadDeadline(t) }
func (p *holeClientPath) SetWriteDeadline(t time.Time) error        { return p.conn.SetWriteDeadline(t) }
func (p *holeClientPath) Close() error                              { return p.conn.Close() }

func openHolePath(ctx context.Context, platform Platform, g *holeGrant, side int, allocation ...*natAllocationGate) (*holeClientPath, error) {
	address, err := platform.ResolveUDP(ctx, g.Endpoint)
	if err != nil {
		return nil, err
	}
	network, local := "udp4", "0.0.0.0:0"
	if address.IP.To4() == nil {
		network, local = "udp6", "[::]:0"
	}
	if len(allocation) > 0 {
		release, err := allocation[0].acquire(ctx)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	conn, err := platform.ListenPacket(ctx, network, local)
	if err != nil {
		return nil, err
	}
	auth, err := newHoleAuth(g)
	if err != nil {
		conn.Close()
		return nil, err
	}
	other, _ := newHoleAuth(g)
	p := &holeClientPath{conn: conn, remote: address, side: side, readAuth: auth, writeAuth: other}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Now()) })
	defer stop()
	for ctx.Err() == nil {
		if _, err = p.send(holeRegister, []byte{holeObserveAddress}); err != nil {
			break
		}
		_ = conn.SetReadDeadline(time.Now().Add(250 * time.Millisecond))
		n, a, e := conn.ReadFrom(p.readBuffer[:])
		if e != nil {
			if timeout, ok := e.(net.Error); ok && timeout.Timeout() {
				continue
			}
			err = e
			break
		}
		b := p.readBuffer[:n]
		if a.String() != address.String() || !p.valid(b) || int(b[5]) != side {
			continue
		}
		if b[4] == holeChallenge && n == holeHeader+16 && p.responseReplay.accept(binarySequence(b)) {
			_, err = p.send(holeConfirm, b[holeHeader:])
			if err != nil {
				break
			}
		}
		if p.acceptAck(b) {
			_ = conn.SetReadDeadline(time.Time{})
			return p, nil
		}
	}
	conn.Close()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, err
}

func (p *icePeer) attemptHole(a *iceAttempt) {
	defer a.cancel()
	defer a.process.finish("cancelled", "Hole 中继连接尝试已取消")
	if a.ready.RetryAfterMS > 0 {
		timer := time.NewTimer(time.Duration(a.ready.RetryAfterMS) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-a.ctx.Done():
			return
		case <-timer.C:
		}
	}
	started := time.Now()
	g := a.ready.Hole
	if g == nil || g.Error != "" {
		message := "Hole 中继路径不可用"
		code := "hole_unavailable"
		if g != nil {
			message = g.Error
			if g.ErrorCode != "" {
				code = g.ErrorCode
			}
		}
		p.failed(a, &Fault{Code: code, Message: message})
		return
	}
	// Signaling failures must interrupt registration and the QUIC handshake too.
	failureDone := make(chan struct{})
	go func() {
		defer close(failureDone)
		select {
		case err := <-a.failed:
			p.failed(a, err)
			a.cancel()
		case <-a.ctx.Done():
		}
	}()
	defer func() { a.cancel(); <-failureDone }()
	platform, err := p.coordinator.pin(a.ctx)
	if err != nil {
		p.failed(a, err)
		return
	}
	var release func()
	if p.parallelParent.Load() != nil {
		a.processStep("reservation", "等待本机 NAT 分配时段以注册 Hole 中继", 0, 0)
		queueCtx, stopQueue := authorizationContext(a.ctx, a.ready)
		release, err = p.coordinator.natAllocation.acquire(queueCtx)
		stopQueue()
		if err != nil {
			p.failed(a, err)
			return
		}
		defer release()
	}
	// Waiting for foreground prediction must not spend the relay handshake budget.
	handshakeCtx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
	defer cancel()
	a.processStep("coordination", "注册并确认 Hole 中继路径", 0, 0)
	side := 0
	if p.coordinator.deviceID() == g.Devices[1] {
		side = 1
	}
	packet, err := openHolePath(handshakeCtx, platform, g, side)
	if release != nil {
		release()
	}
	if err != nil {
		p.failed(a, err)
		return
	}
	defer packet.Close()
	transport := &quic.Transport{Conn: packet}
	defer transport.Close()
	heartbeatCtx, stopHeartbeat := context.WithCancel(a.ctx)
	defer stopHeartbeat()
	done := make(chan struct{})
	defer func() { stopHeartbeat(); <-done }()
	go func() {
		defer close(done)
		interval := holeRegisterInterval
		if g.LocalManagement {
			interval = time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		registerAt := time.Now().Add(holeRegisterInterval)
		for {
			select {
			case <-heartbeatCtx.Done():
				return
			case now := <-ticker.C:
				age := packet.responseAge(now)
				if g.LocalManagement && age >= holeResponseTimeout {
					// A relay may have lost its routes without closing our UDP
					// socket. Wake delegated signaling through normal path loss.
					_ = packet.Close()
					return
				}
				if !now.Before(registerAt) || (g.LocalManagement && age >= holeRegisterInterval) {
					if _, err := packet.send(holeRegister, []byte{holeObserveAddress}); err != nil {
						_ = packet.Close()
						return
					}
					registerAt = now.Add(holeRegisterInterval)
				}
			}
		}
	}()
	tlsConfig := p.coordinator.identity.Clone()
	tlsConfig.NextProtos = []string{holeALPN}
	tlsConfig.ClientAuth = tls.RequireAnyClientCert
	tlsConfig.InsecureSkipVerify = true
	var mismatch atomic.Bool
	tlsConfig.VerifyConnection = func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) > 0 {
			sum := sha256.Sum256(state.PeerCertificates[0].Raw)
			if hex.EncodeToString(sum[:]) == a.ready.PeerFingerprint {
				return nil
			}
		}
		mismatch.Store(true)
		return &Fault{Code: "peer_identity_mismatch", Message: "Hole 路径端到端证书校验失败"}
	}
	var conn *quic.Conn
	a.processStep("quic", "通过 Hole 中继执行 QUIC 握手", 0, 0)
	if p.coordinator.deviceID() == a.ready.InitiatorID {
		conn, err = transport.Dial(handshakeCtx, packet.PeerAddr(), tlsConfig, iceQUICConfig("hole"))
	} else {
		var listener *quic.Listener
		listener, err = transport.Listen(tlsConfig, iceQUICConfig("hole"))
		if err == nil {
			defer listener.Close()
			conn, err = listener.Accept(handshakeCtx)
		}
	}
	if err != nil {
		if mismatch.Load() {
			err = &Fault{Code: "peer_identity_mismatch", Message: "Hole 路径端到端证书校验失败"}
		}
		p.failed(a, err)
		return
	}
	defer conn.CloseWithError(0, "Hole path ended")
	datagrams := conn.ConnectionState().SupportsDatagrams
	if !datagrams.Local || !datagrams.Remote {
		p.failed(a, &Fault{Code: "protocol_mismatch", Message: "Hole 路径需要 QUIC DATAGRAM"})
		return
	}
	a.processStep("mux", "通过 Hole 中继协商身份与业务通道", 0, 0)
	mux, err := newMuxPeer(a.ctx, p, conn, a.ready)
	if err != nil {
		p.failed(a, err)
		return
	}
	cleanup := sync.OnceFunc(func() { _ = transport.Close(); _ = packet.Close() })
	live := &liveICETransport{ready: a.ready, pathType: "hole", mux: mux, session: conn, hole: packet, cancel: a.cancel, fixedCleanup: cleanup}
	activation := p.activationMutex()
	activation.Lock()
	p.mu.Lock()
	if p.pending != a || p.closed || a.ctx.Err() != nil {
		p.mu.Unlock()
		activation.Unlock()
		live.close()
		return
	}
	old := p.active
	p.active, p.pending = live, nil
	p.stats.State, p.stats.Error = "active", nil
	p.stats.PathType, p.stats.LocalType, p.stats.RemoteType = "hole", "hole", "hole"
	p.stats.RTTMS = 0
	p.stats.RelayDevice, p.stats.RelayEndpoint, p.stats.RelayAccessAddress = g.Device, g.Endpoint, packet.remote.String()
	p.stats.LocalAddress, p.stats.RemoteAddress = packet.LocalAddr().String(), packet.remote.String()
	p.stats.LocalRelayProtocol, p.stats.RelayProtocol = "udp", "udp"
	p.stats.AddressFamily = "IPv4"
	if packet.remote.IP.To4() == nil {
		p.stats.AddressFamily = "IPv6"
	}
	p.stats.ConnectMS = time.Since(started).Milliseconds()
	p.stats.RelayState = "active"
	p.upgradeFailures = 0
	p.nextUpgrade = time.Now().Add(upgradeInitialDelay)
	p.mu.Unlock()
	p.coordinator.natConnectionEstablished()
	selected := p.installParallelRelay(live)
	if selected && mux.roomEnabled {
		p.coordinator.room.attach(mux)
	}
	activation.Unlock()
	a.processStep("connected", "Hole 中继业务通道已就绪", 0, 0)
	a.process.finish("connected", "Hole 中继已连接")
	mux.syncMappings()
	if old != nil {
		old.close()
	}
	p.stateChanged()
	status := signalMessage("transport_established")
	status.PathType = live.pathType
	status.TransportID, status.TransportGeneration = a.ready.TransportID, a.ready.TransportGeneration
	_ = p.coordinator.send(status)
	select {
	case <-a.ctx.Done():
	case <-mux.ctx.Done():
	}
	live.close()
	if a.ready.Voice {
		if voice := p.coordinator.voiceRuntimePtr(); voice != nil {
			voice.unbindPeer(a.ready.PeerDevice, mux)
		}
	}
	p.mu.Lock()
	current := p.active == live
	currentReady := p.ready
	if current {
		p.active = nil
		p.stats.State = "reconnecting"
		p.stats.RTTMS = 0
	}
	p.mu.Unlock()
	if current {
		current = p.lostParallelRelay(live)
	}
	if current && p.ctx.Err() == nil {
		p.stateChanged()
		if currentReady.UpgradeProbe || currentReady.UpgradeIdle {
			request := signalMessage("transport_restart")
			request.TransportID, request.ExpectedGeneration, request.Reason = currentReady.TransportID, currentReady.TransportGeneration, "upgrade_path_lost"
			_ = p.coordinator.send(request)
			return
		}
		p.restartFrom(currentReady, "direct", "path_lost")
	}
}
