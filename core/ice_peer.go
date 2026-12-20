package core

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/apernet/quic-go"
	"github.com/pion/ice/v4"
	"github.com/pion/stun/v4"
	"hole/core/internal/nat"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

type iceAttempt struct {
	networkEpoch    uint64
	stunExits       []natExit
	cache           *punchCache
	punchSuccess    *natPunchSuccess
	pairPayload     *pairCachePayload
	pairSuccess     *pairCacheSuccess
	directExhausted bool
	punchBuffered   []natPunchSignal // owned by the attempt's signaling reader
	ctx             context.Context
	cancel          context.CancelFunc
	ready           iceSignalMessage
	events          chan iceSignalMessage
	failed          chan error
	diagnostics     *iceDiagnostics
	process         *natProcessRun
	discovery       *natProcessRecorder // foreground sampling belongs to this attempt
	incoming        chan *fixedIncoming
	fixedClaimed    bool // protected by icePeer.mu
	upgradeCommit   chan struct{}
	commitOnce      sync.Once
}
type liveICETransport struct {
	ready        iceSignalMessage
	pathType     string
	mux          *muxPeer
	agent        *ice.Agent
	connection   *ice.Conn
	packet       *icePacketConn
	quic         *quic.Transport
	session      *quic.Conn
	hole         *holeClientPath
	cancel       context.CancelFunc
	expires      int64
	once         sync.Once
	fixedCleanup func()
	pairMu       sync.Mutex
	pairClosed   bool
	pairEnded    func()
}

func (t *liveICETransport) onPairEnd(fn func()) {
	t.pairMu.Lock()
	closed := t.pairClosed
	if !closed {
		t.pairEnded = fn
	}
	t.pairMu.Unlock()
	if closed {
		fn()
	}
}

func (t *liveICETransport) close() {
	t.once.Do(func() {
		t.pairMu.Lock()
		t.pairClosed = true
		ended := t.pairEnded
		t.pairMu.Unlock()
		if ended != nil {
			ended()
		}
		// Send the QUIC close while the bound UDP path is still available.
		t.mux.stop()
		t.cancel()
		t.mux.close()
		if t.fixedCleanup != nil {
			t.fixedCleanup()
			return
		}
		_ = t.quic.Close()
		if t.packet != nil {
			_ = t.packet.Close()
		}
		if t.agent != nil {
			_ = t.agent.Close()
		}
	})
}

type icePeer struct {
	iceExits            []natExit
	iceEpoch            uint64
	process             natProcessRecorder
	natPublished        string
	natPublishedAt      time.Time
	coordinator         *iceCoordinator
	ctx                 context.Context
	cancel              context.CancelFunc
	mu                  sync.Mutex
	activationMu        sync.Mutex          // serialize sender binding with path selection
	activation          *sync.Mutex         // immutable; shared with the startup relay
	recorder            *natProcessRecorder // immutable; survives relay promotion
	generationFloor     uint64              // highest accepted generation, including discarded startup candidates
	ready               iceSignalMessage
	pending             *iceAttempt
	active              *liveICETransport
	parallelParent      atomic.Pointer[icePeer] // cleared when the startup relay becomes the primary peer
	parallelRelay       *icePeer                // a second attempt, never another registered pair
	retiring            *liveICETransport       // retained until both endpoints install the upgrade
	stats               PeerTransportSnapshot
	requestedGeneration uint64
	closed              bool
	terminal            bool
	online              bool
	workers             sync.WaitGroup
	nextUpgrade         time.Time
	upgradeFailures     int
	upgradeRequested    bool
}

func newICEPeer(c *iceCoordinator, m iceSignalMessage) *icePeer {
	return newICEPeerWithParent(c, m, nil)
}
func newICEPeerWithParent(c *iceCoordinator, m iceSignalMessage, parent *icePeer) *icePeer {
	ctx, cancel := context.WithCancel(c.ctx)
	p := &icePeer{coordinator: c, ctx: ctx, cancel: cancel, stats: PeerTransportSnapshot{PeerID: m.PeerDevice, Platform: m.PeerPlatform, TransportID: m.TransportID, Profile: m.Profile, Voice: m.Voice, State: "connecting"}}
	p.activation, p.recorder = &p.activationMu, &p.process
	if parent != nil {
		p.parallelParent.Store(parent)
		p.activation, p.recorder = parent.activationMutex(), parent.processRecorder()
	}
	p.workers.Add(1)
	go func() { defer p.workers.Done(); p.maintain() }()
	return p
}
func (p *icePeer) peerID() string { p.mu.Lock(); defer p.mu.Unlock(); return p.ready.PeerDevice }
func (p *icePeer) records() []peerMappingRecord {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]peerMappingRecord{}, p.ready.Mappings...)
}
func (p *icePeer) mapping(id string) (peerMappingRecord, bool) {
	for _, r := range p.records() {
		if r.ID == id && p.coordinator.allowed(r) {
			return r, true
		}
	}
	return peerMappingRecord{}, false
}
func (p *icePeer) allowNew() bool {
	p.mu.Lock()
	until := p.ready.LeaseUntil
	local := p.ready.localAuthorization()
	closed := p.closed || !p.online
	p.mu.Unlock()
	return !closed && (local || (p.coordinator.signalOnline() && until > time.Now().UnixMilli()))
}
func (p *icePeer) authorized(r peerMappingRecord) bool {
	p.mu.Lock()
	until := p.ready.LeaseUntil
	local := p.ready.localAuthorization()
	closed := p.closed
	p.mu.Unlock()
	current, ok := p.mapping(r.ID)
	return !closed && ok && current == r && (local || until > time.Now().UnixMilli())
}
func (p *icePeer) update(m iceSignalMessage) {
	if p.coordinator.auth != nil {
		// Deferred admission must return to this lifecycle, including an
		// unregistered startup relay that shares its parent's transport ID.
		m.authPeer = p
		if !p.coordinator.auth.authorize(&m) || p.restartAuthentication(m) {
			return
		}
	}
	p.syncParallelRelay(m)
	customOrderConfigured := len(p.coordinator.request().Config.TURN.Order) > 0
	p.mu.Lock()
	if p.closed || !p.acceptsGenerationLocked(m.TransportGeneration) {
		p.mu.Unlock()
		return
	}
	old := p.ready
	if old.TransportGeneration != m.TransportGeneration {
		p.stats.PeerNAT = NATSnapshot{}
		p.natPublished = ""
		p.natPublishedAt = time.Time{}
	}
	wasOnline := p.online
	p.online = true
	identityChanged := old.PeerFingerprint != "" && (old.PeerFingerprint != m.PeerFingerprint || old.PeerRuntimeID != m.PeerRuntimeID)
	if identityChanged {
		p.stats.PunchDiagnostics = nil
		p.processRecorder().reset()
	}
	p.ready = m
	p.generationFloor = max(p.generationFloor, m.TransportGeneration)
	// Keep the room identity ordered with accepted transport generations.
	peerPlatform := m.PeerPlatform
	if !peerPlatform.Valid() {
		peerPlatform = ""
	}
	p.coordinator.room.bindPeer(m.PeerDevice, m.PeerRuntimeID, m.PeerFingerprint, m.PeerCoreVersion, peerPlatform)
	p.stats.Platform = peerPlatform
	p.stats.Profile = m.Profile
	p.stats.FixedEndpoint, p.stats.ListenerID, p.stats.DialerID = m.FixedEndpoint, m.ListenerID, m.DialerID
	p.stats.Voice = m.Voice
	if m.Hole != nil {
		p.stats.RelayDevice, p.stats.RelayEndpoint = m.Hole.Device, m.Hole.Endpoint
	} else {
		p.stats.RelayDevice, p.stats.RelayEndpoint, p.stats.RelayAccessAddress = "", "", ""
	}
	if m.PeerRelay != nil {
		p.stats.RelayDevice = m.PeerRelay.Device
	}
	p.stats.LeaseUntil = m.LeaseUntil
	p.stats.RelayPolicy = m.RelayPolicy
	p.stats.RelayRound = 0
	if m.RelayRound != nil {
		p.stats.RelayRound = *m.RelayRound
	}
	p.stats.RelayOrder = slices.Clone(m.RelayOrder)
	p.stats.PeerRelayOrder = slices.Clone(m.PeerRelayOrder)
	fallbackNotice := m.Profile == ProfileICE && customOrderConfigured && m.RelayRound == nil && !p.stats.RelayOrderFallback
	p.stats.RelayOrderFallback = m.Profile == ProfileICE && customOrderConfigured && m.RelayRound == nil
	p.stats.MappingCount = len(m.Mappings)
	active := p.active
	retireHole := active != nil && active.ready.Phase == "hole" && !active.ready.localAuthorization() && (m.Hole == nil || m.Hole.Error != "" || active.ready.Hole == nil || active.ready.Hole.Route != m.Hole.Route)
	retireActive := retireHole || identityChanged || (active != nil && (active.ready.Profile != m.Profile || (m.Profile == ProfileFixed && (active.ready.FixedEndpoint != m.FixedEndpoint || active.ready.ListenerID != m.ListenerID)))) || (m.RelayRequired && active != nil && !relayReadyConforms(active.ready, m.RelayOnly))
	retireActive = retireActive || (active != nil && !active.mux.liveConfig && active.ready.Voice != m.Voice)
	// Hole grants are revoked when their relay generation changes. TURN paths
	// remain usable during credential renewal until a replacement is ready.
	retireActive = retireActive || (p.parallelParent.Load() != nil && active != nil && active.ready.Phase == "hole" && active.ready.TransportGeneration != m.TransportGeneration)
	if retireActive {
		p.active = nil
		p.stats.RTTMS = 0
		if p.pending != nil {
			p.pending.cancel()
			p.pending = nil
		}
	}
	var retired *liveICETransport
	if p.retiring != nil && (retireActive || !m.UpgradeProbe || m.UpgradeIdle || p.active == nil || p.active.ready.TransportGeneration != m.TransportGeneration) {
		retired, p.retiring = p.retiring, nil
	}
	same := old.TransportGeneration == m.TransportGeneration
	if m.UpgradeIdle {
		if p.pending != nil {
			p.pending.cancel()
			p.pending = nil
		}
		if !old.UpgradeIdle || !same {
			p.deferUpgradeLocked(time.Now())
		}
		p.requestedGeneration = 0
		p.upgradeRequested = false
	}
	if same && p.upgradeRequested && !m.UpgradeProbe && !m.UpgradeIdle {
		p.requestedGeneration = 0
		p.upgradeRequested = false
	}
	if same && m.Phase == "hole" && m.Hole != nil && m.Hole.Error != "" && p.pending != nil {
		code := m.Hole.ErrorCode
		if code == "" {
			code = "hole_unavailable"
		}
		select {
		case p.pending.failed <- &Fault{Code: code, Message: m.Hole.Error}:
		default:
		}
	}
	need := !same && !p.closed && !m.RoomControl && !m.UpgradeIdle
	if need {
		epoch := p.coordinator.networkEpoch.Load()
		if p.pending != nil {
			p.pending.cancel()
		}
		ctx, cancel := context.WithCancel(p.ctx)
		a := &iceAttempt{ctx: ctx, cancel: cancel, ready: m, events: make(chan iceSignalMessage, maxICECandidates+4), failed: make(chan error, 1), incoming: make(chan *fixedIncoming, 1)}
		a.networkEpoch = epoch
		if m.DirectStage == "punch" && old.DirectStage == "ice" && p.iceEpoch == epoch &&
			!identityChanged && m.TransportID == old.TransportID {
			a.stunExits = p.iceExits
		}
		p.iceExits, p.iceEpoch = nil, epoch
		if m.UpgradeProbe {
			a.upgradeCommit = make(chan struct{})
		}
		if m.Profile == ProfileICE {
			a.process = p.processRecorder().begin(m)
		}
		p.pending = a
		p.requestedGeneration = 0
		p.upgradeRequested = false
		p.terminal = false
		p.stats.State = "connecting"
		p.stats.Phase = m.Phase
		p.stats.Generation = m.TransportGeneration
		if m.Profile != ProfileFixed || m.RetryAfterMS == 0 {
			p.stats.Error = nil
		}
		p.stats.LocalCandidates = 0
		p.stats.RemoteCandidates = 0
		p.stats.PortMapping = nat.MappingSnapshot{}
		p.stats.LocalRelayProtocol = ""
		p.stats.RelayProtocol = ""
		p.stats.RemoteRelayProtocol = ""
		p.stats.DatagramLimit = 0
		p.stats.RTTMS = 0
		p.stats.CandidatePairs = nil
		p.workers.Add(1)
		go func() {
			defer p.workers.Done()
			if m.Profile == ProfileFixed {
				p.attemptFixed(a)
			} else if m.Phase == "peer_relay" {
				p.attemptPeerRelay(a)
			} else if m.Phase == "hole" {
				p.attemptHole(a)
			} else {
				p.attempt(a)
			}
		}()
	}
	p.mu.Unlock()
	if m.UpgradeCommit {
		p.commitUpgrade(m.TransportGeneration)
	}
	if fallbackNotice && p.coordinator.emit != nil {
		p.coordinator.emit(Event{Kind: "transport", State: "relay_order_fallback", Peer: m.PeerDevice, Profile: ProfileICE,
			Phase: m.Phase, TransportGeneration: m.TransportGeneration,
			Error: &Fault{Code: "relay_order_unsupported", Message: "对端或协调服务不支持自定义 TURN 顺序，已回退默认顺序"}})
	}
	if need || !wasOnline || !slices.Equal(old.Mappings, m.Mappings) {
		p.stateChanged()
	}
	if retireActive && active != nil {
		p.lostParallelRelay(active)
		active.close()
	}
	if retired != nil {
		retired.close()
	}
	if identityChanged {
		if p.coordinator.auth != nil {
			p.coordinator.auth.forgetIdentityBindings(peerAuthIdentity{old.PeerDevice, old.PeerRuntimeID, old.PeerFingerprint})
		}
		for _, r := range old.Mappings {
			p.coordinator.sessions.terminate(r.ID, old.PeerFingerprint)
		}
	}
	for _, r := range old.Mappings {
		keep := false
		for _, n := range m.Mappings {
			if n == r {
				keep = true
				break
			}
		}
		if !keep {
			p.coordinator.sessions.terminate(r.ID, old.PeerFingerprint)
		}
	}
	for _, r := range m.Mappings {
		p.coordinator.sessions.claimPeer(r.ID, m.PeerDevice, m.PeerFingerprint)
	}
	if active != nil && !retireActive {
		active.mux.syncMappings()
	}
	if same {
		p.mu.Lock()
		retry := p.ready.TransportGeneration == m.TransportGeneration && p.active == nil && p.pending == nil && p.parallelRelay == nil && !p.terminal && p.requestedGeneration != m.TransportGeneration
		p.mu.Unlock()
		if retry {
			p.restartFrom(m, "direct", "retry")
		}
	}
}
func (p *icePeer) receive(m iceSignalMessage) {
	if peer := p.signalPeer(m.TransportGeneration); peer != p {
		peer.receive(m)
		return
	}
	p.mu.Lock()
	if m.Type == "nat_status" {
		if p.closed || m.TransportID != p.ready.TransportID || m.TransportGeneration != p.ready.TransportGeneration || m.NAT == nil {
			p.mu.Unlock()
			return
		}
		p.stats.PeerNAT = m.NAT.Snapshot.Current()
		p.mu.Unlock()
		return
	}
	a := p.pending
	p.mu.Unlock()
	if a == nil || a.ready.Profile == ProfileFixed || m.TransportGeneration != a.ready.TransportGeneration {
		return
	}
	if p.coordinator.auth != nil && m.Type == "nat_punch" && m.Punch != nil && (m.Punch.Kind == "start_echo" || m.Punch.Kind == "go" && m.Punch.Nonce != "") && a.ready.PunchStart != natPunchStart {
		// Worker timing hints cannot satisfy the legacy peer-to-peer GO barrier.
		return
	}
	select {
	case <-a.ctx.Done():
	case a.events <- m:
	default:
		select {
		case a.failed <- errors.New("ICE candidate queue limit"):
		default:
		}
	}
}
func (p *icePeer) offline(reason string) {
	if relay := p.relayPeer(); relay != nil {
		relay.offline(reason)
	}
	p.mu.Lock()
	p.online = false
	p.requestedGeneration = 0
	if p.pending != nil {
		p.pending.cancel()
		p.pending = nil
	}
	p.stats.State = "paused"
	if reason == "signal_offline" {
		p.terminal = false
	}
	active := p.active
	retiring := p.retiring
	if reason == "mapping_removed" || reason == "peer_runtime_changed" || reason == "revoked" || reason == "signal_offline" {
		p.retiring = nil
	}
	if active != nil && reason == "signal_offline" {
		// A signaling reconnect can replay the same generation. Retire the
		// closed path so that replay starts a fresh ICE attempt.
		p.active = nil
		p.stats.RTTMS = 0
	}
	records := append([]peerMappingRecord{}, p.ready.Mappings...)
	fp := p.ready.PeerFingerprint
	p.mu.Unlock()
	p.stateChanged()
	revoked := reason == "mapping_removed" || reason == "peer_runtime_changed" || reason == "revoked"
	if revoked {
		for _, r := range records {
			p.coordinator.sessions.terminate(r.ID, fp)
		}
	}
	// Signaling reconnect retires the media path, but authenticated application
	// sessions still belong to the unchanged mapping and can resume on its replacement.
	if (revoked || reason == "signal_offline") && active != nil {
		active.close()
		if active.ready.Voice {
			if voice := p.coordinator.voiceRuntimePtr(); voice != nil {
				voice.unbindPeer(active.ready.PeerDevice, active.mux)
			}
		}
	}
	if (revoked || reason == "signal_offline") && retiring != nil {
		retiring.close()
	}
}
func (p *icePeer) refreshPolicy() {
	p.mu.Lock()
	active := p.active
	p.mu.Unlock()
	if active != nil {
		active.mux.syncMappings()
	}
}
func (p *icePeer) emitMapping(id, state, protocol string) {
	p.mu.Lock()
	peer := p.ready.PeerDevice
	path := p.stats.RemoteAddress
	profile := p.ready.Profile
	p.mu.Unlock()
	p.coordinator.emit(Event{Kind: "mapping", MappingID: id, Protocol: protocol, State: state, Peer: peer, Path: path, Profile: profile})
}

// Retire paths created without the new constraint before starting its generation.
// This also runs on local configuration changes without waiting for the Worker.
func relayReadyConforms(m iceSignalMessage, localOnly bool) bool {
	return m.RelayRequired && (!localOnly || m.RelayOnly)
}

func (p *icePeer) requireRelay(localOnly bool) {
	if relay := p.relayPeer(); relay != nil {
		relay.requireRelay(localOnly)
	}
	p.mu.Lock()
	if p.pending != nil && !relayReadyConforms(p.pending.ready, localOnly) {
		p.pending.cancel()
		p.pending = nil
	}
	var retired *liveICETransport
	if p.active != nil && !relayReadyConforms(p.active.ready, localOnly) {
		retired, p.active = p.active, nil
		p.stats.State = "reconnecting"
		p.stats.RTTMS = 0
	}
	var retiring *liveICETransport
	if p.retiring != nil && !relayReadyConforms(p.retiring.ready, localOnly) {
		retiring, p.retiring = p.retiring, nil
	}
	p.mu.Unlock()
	if retired != nil {
		// submit runs under the Engine lock: stop traffic now, but let the
		// owning attempt drain its workers without waiting under that lock.
		retired.cancel()
		_ = retired.session.CloseWithError(0, "relay policy changed")
	}
	if retiring != nil {
		retiring.cancel()
		_ = retiring.session.CloseWithError(0, "relay policy changed")
	}
}
func (p *icePeer) mappingError(id string, err error) {
	p.mu.Lock()
	profile := p.ready.Profile
	p.mu.Unlock()
	p.coordinator.emit(Event{Kind: "mapping", MappingID: id, State: "error", Profile: profile, Error: classifyError(err)})
}
func (p *icePeer) restart(phase, reason string) {
	p.mu.Lock()
	current := p.ready
	p.mu.Unlock()
	p.restartFrom(current, phase, reason)
}

func (p *icePeer) restartFrom(current iceSignalMessage, phase, reason string) {
	if current.RelayRound != nil {
		round := 0
		if current.RelayPairing == relayPairingAll {
			if phase != "direct" {
				round = *current.RelayRound
			}
		} else if phase == "relay_wait" || reason == "turn_refresh" {
			round = *current.RelayRound
		} else if phase != "direct" {
			for i, token := range current.RelayOrder {
				if relayTypePhase(token) == phase {
					round = i + 1
					break
				}
			}
		}
		p.restartWithRoundFrom(current, &round, phase, reason, nil)
		return
	}
	p.restartWithRoundFrom(current, nil, phase, reason, nil)
}

func (p *icePeer) restartRound(round int, phase, reason string) {
	p.restartWithRound(&round, phase, reason)
}

func (p *icePeer) restartWithRound(round *int, phase, reason string) {
	p.mu.Lock()
	current := p.ready
	p.mu.Unlock()
	p.restartWithRoundFrom(current, round, phase, reason, nil)
}

// A failed attempt keeps its pending slot until its restart is reserved. Neither
// maintain nor a delayed failure may turn that request into a newer generation.
func (p *icePeer) restartWithRoundFrom(m iceSignalMessage, round *int, phase, reason string, failed *iceAttempt) {
	defer func() {
		if failed != nil {
			p.mu.Lock()
			if p.pending == failed {
				p.pending = nil
			}
			p.mu.Unlock()
			p.stateChanged()
		}
	}()
	signalOnline := p.coordinator.signalOnline()
	p.mu.Lock()
	if p.closed || !p.online || m.TransportGeneration == 0 || p.ready.TransportID != m.TransportID || p.ready.TransportGeneration != m.TransportGeneration || p.requestedGeneration == m.TransportGeneration ||
		(failed == nil && p.pending != nil) || (failed != nil && p.pending != failed) {
		p.mu.Unlock()
		return
	}
	retained := p.active != nil && p.active.mux != nil && p.active.mux.ctx.Err() == nil
	if retained {
		if failed == nil && reason != "turn_refresh" {
			p.mu.Unlock()
			return
		}
		if failed != nil {
			// A manual search may move from ICE to prediction while retaining a
			// direct path, but must not downgrade that path after prediction fails.
			iceToPunch := m.Phase == "direct" && m.DirectOrder == directOrderICEFirst && m.DirectStage == "ice" && reason == "ice_failed"
			wrapped := (round != nil && *round == 0) || (round == nil && phase == "direct")
			if !m.ManualProbe || (p.active.pathType == "direct" && !iceToPunch) || (wrapped && !iceToPunch) {
				p.stats.State = "active"
				p.mu.Unlock()
				return
			}
		}
	}
	if !signalOnline {
		p.mu.Unlock()
		room := p.coordinator.room
		if room != nil && room.enabled() && !m.RoomControl {
			request := signalMessage("transport_restart")
			request.TransportID, request.ExpectedGeneration = m.TransportID, m.TransportGeneration
			request.Phase, request.RelayRound, request.Reason = phase, round, reason
			_ = p.coordinator.send(request)
		}
		return
	}
	if m.Profile == ProfileFixed {
		phase = "fixed"
		round = nil
	}
	p.requestedGeneration = m.TransportGeneration
	p.stats.RetryCount++
	if failed != nil {
		p.pending = nil
	}
	p.mu.Unlock()
	request := signalMessage("transport_restart")
	request.TransportID = m.TransportID
	request.ExpectedGeneration = m.TransportGeneration
	request.Phase = phase
	if m.RelayPairing == relayPairingAll {
		request.Phase = ""
	}
	request.RelayRound = round
	request.Reason = reason
	if err := p.coordinator.send(request); err != nil {
		p.mu.Lock()
		if p.requestedGeneration == m.TransportGeneration {
			p.requestedGeneration = 0
		}
		p.mu.Unlock()
	}
}

func (p *icePeer) renominate() {
	if !p.coordinator.signalOnline() && (p.coordinator.room == nil || !p.coordinator.room.enabled()) {
		return
	}

	p.mu.Lock()
	if p.closed || !p.online || p.terminal || p.active == nil || p.pending != nil || p.ready.TransportGeneration == 0 || p.requestedGeneration == p.ready.TransportGeneration {
		p.mu.Unlock()
		return
	}
	m := p.ready
	p.requestedGeneration = m.TransportGeneration
	p.stats.RetryCount++
	request := signalMessage("transport_restart")
	request.TransportID = m.TransportID
	request.ExpectedGeneration = m.TransportGeneration
	request.Phase = "direct"
	if m.Profile == ProfileFixed {
		request.Phase = "fixed"
	}
	if m.RelayPairing == relayPairingAll {
		request.Phase = ""
	}
	if m.RelayRound != nil {
		round := 0
		request.RelayRound = &round
	}
	request.Reason = "manual_renomination"
	p.mu.Unlock()
	if err := p.coordinator.send(request); err != nil {
		p.mu.Lock()
		if p.requestedGeneration == m.TransportGeneration {
			p.requestedGeneration = 0
		}
		p.mu.Unlock()
	}
}
func (p *icePeer) transportEvent(a *iceAttempt, state string, fault *Fault) {
	p.coordinator.emit(Event{Kind: "transport", State: state, Peer: a.ready.PeerDevice, Profile: a.ready.Profile,
		Phase: a.ready.Phase, TransportGeneration: a.ready.TransportGeneration, Error: fault})
}

// Notify hosts when snapshot-visible transport state changes. CLI can remain
// entirely event-driven; byte counters, RTT samples and lease renewals do not
// emit these notifications.
func (p *icePeer) stateChanged() {
	if p.coordinator.emit == nil {
		return
	}
	p.mu.Lock()
	peer, profile := p.ready.PeerDevice, p.ready.Profile
	p.mu.Unlock()
	p.coordinator.emit(Event{Kind: "transport", State: "changed", Peer: peer, Profile: profile})
}
func terminalTransportFault(fault *Fault) bool {
	return fault.Code == "protocol_mismatch" || fault.Code == "peer_identity_mismatch" || fault.Code == "peer_upgrade_required"
}

func (p *icePeer) failed(a *iceAttempt, err error) {
	detail := redact(err.Error(), p.coordinator.request().Config)
	if a.diagnostics != nil {
		detail = a.diagnostics.redact(err.Error())
	}
	a.process.finish("failed", detail)
	if a.ctx.Err() != nil {
		return
	}
	if a.ready.UpgradeProbe {
		p.failedUpgrade(a, err)
		return
	}
	fault := classifyError(err)
	if a.ready.DirectStage == "pair" {
		fault = &Fault{Code: "ice_path_failed", Message: "配对缓存重连失败：" + detail}
	}
	switch fault.Code {
	case "network_error", "network_dns_failed", "network_timeout", "network_unreachable", "connection_refused", "connection_closed", "tls_certificate_invalid":
		fault = &Fault{Code: "ice_path_failed", Message: "当前网络路径尚未连通：" + detail}
		if a.ready.Profile == ProfileFixed {
			fault = &Fault{Code: "fixed_path_failed", Message: "固定入口 " + a.ready.FixedEndpoint + " 连接失败：" + detail}
		}
	}
	if a.diagnostics != nil {
		fault.Message = a.diagnostics.redact(fault.Message)
	} else {
		fault.Message = redact(fault.Message, p.coordinator.request().Config)
	}
	p.mu.Lock()
	if p.pending != a {
		p.mu.Unlock()
		return
	}
	p.stats.State = "reconnecting"
	p.stats.Error = fault
	p.terminal = terminalTransportFault(fault)
	fatal := p.terminal
	if fatal {
		p.pending = nil
		p.stats.State = "error"
	}
	p.mu.Unlock()
	// Emit the cause first, then cancel before any deferred QUIC/ICE cleanup
	// closes candidate sockets and produces misleading read-error warnings.
	defer a.cancel()
	state := "retrying"
	if fatal {
		state = "error"
	}
	if a.diagnostics != nil {
		a.diagnostics.failed(err)
	}
	p.transportEvent(a, state, fault)
	if fatal {
		report := signalMessage("transport_failed")
		report.TransportID = a.ready.TransportID
		report.TransportGeneration = a.ready.TransportGeneration
		report.Code = fault.Code
		_ = p.coordinator.send(report)
	} else {
		reason := "path_failed"
		if a.ready.DirectStage == "pair" {
			if p.coordinator.pairs != nil {
				p.coordinator.pairs.reject(a.ready.PairCache)
			}
			var round *int
			if a.ready.RelayRound != nil {
				zero := 0
				round = &zero
			}
			p.restartWithRoundFrom(a.ready, round, "direct", "pair_failed", a)
			return
		}
		if a.ready.Phase == "direct" && a.ready.DirectOrder == directOrderICEFirst && a.ready.DirectStage == "ice" {
			reason = "ice_failed"
		}
		if a.directExhausted {
			reason = "direct_exhausted"
		}
		if a.ready.Profile == ProfileFixed {
			p.restartWithRoundFrom(a.ready, nil, "fixed", "path_failed", a)
		} else if a.ready.Phase == "peer_relay" {
			p.restartWithRoundFrom(a.ready, a.ready.RelayRound, "", "peer_relay_failed", a)
		} else if a.ready.HoleVersion == HoleRelayVersion && a.ready.RelayRound != nil {
			round := nextICERound(*a.ready.RelayRound, len(a.ready.RelayPlan))
			p.restartWithRoundFrom(a.ready, &round, "", reason, a)
		} else if a.ready.RelayPairing == relayPairingAll && a.ready.RelayRound != nil {
			limit := len(relayPairs(a.ready.RelayOrder, a.ready.PeerRelayOrder, true))
			round := nextICERound(*a.ready.RelayRound, limit)
			p.restartWithRoundFrom(a.ready, &round, "", reason, a)
		} else if a.ready.RelayRound != nil {
			nextRound, nextPhase := nextRelayRound(*a.ready.RelayRound, a.ready.RelayOrder, a.ready.PeerRelayOrder)
			p.restartWithRoundFrom(a.ready, &nextRound, nextPhase, reason, a)
		} else {
			next := nextICEPhase(a.ready.Phase, a.ready.RelayPolicy)
			p.restartWithRoundFrom(a.ready, nil, next, reason, a)
		}
	}
}
func newICEAgent(options ...ice.AgentOption) (*ice.Agent, error) {
	// NAT diagnostics and direct-path MTU probing need the reflexive
	// candidate's real base socket, which Pion otherwise hides.
	return ice.NewAgentWithOptions(append(options, ice.WithRevealRelatedAddresses())...)
}

func (p *icePeer) attempt(a *iceAttempt) {
	owned := false
	defer func() {
		if !owned {
			a.process.finish("cancelled", "连接尝试已取消")
			a.cancel()
		}
	}()
	notice := a.ready.PairCache
	cachePending := a.ready.Phase == "direct" && !a.ready.ManualProbe && !a.ready.UpgradeProbe &&
		notice.valid() && notice.EndAt > 0 && time.Now().Before(notice.deadline())
	if a.ready.RetryAfterMS > 0 && !cachePending {
		timer := time.NewTimer(time.Duration(a.ready.RetryAfterMS) * time.Millisecond)
		select {
		case <-a.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	cfg := p.coordinator.request().Config
	a.diagnostics = newICEDiagnostics(a.ctx, a.ready, cfg, p.coordinator.emit)
	if (cfg.ICE.RelayOnly || a.ready.RelayRequired) && a.ready.Phase == "direct" {
		p.failed(a, &Fault{Code: "protocol_mismatch", Message: "仅中继连接不能执行直连尝试"})
		return
	}
	// A replacement coordinator may receive the retained generation after a
	// signaling resume. Request a fresh cache stage before rebuilding that path.
	if cachePending && a.ready.DirectStage != "pair" {
		p.mu.Lock()
		hasActive := p.active != nil
		p.mu.Unlock()
		if !hasActive {
			var round *int
			if a.ready.RelayRound != nil {
				zero := 0
				round = &zero
			}
			p.restartWithRoundFrom(a.ready, round, "direct", "retry", a)
			return
		}
	}
	platform, err := p.coordinator.pin(a.ctx)
	if err != nil {
		p.failed(a, err)
		return
	}
	if source, ok := platform.(interface{ NATNetworkSnapshot() NetworkSnapshot }); ok {
		a.process.network(source.NATNetworkSnapshot())
	}
	if !a.ready.cacheEnabled() {
		a.process.sampling(p.coordinator.localNATProcess())
	}
	var punch *natPunchSession
	if a.ready.Phase == "direct" && a.ready.DirectStage == "pair" {
		resume := p.coordinator.prioritizeNATPunch()
		p.transportEvent(a, "pair_cache", nil)
		started := time.Now()
		live, pairErr := p.reconnectPair(a, platform, cfg)
		resume()
		if pairErr == nil {
			owned = true
			p.serveICETransport(a, live, started)
			return
		}
		if a.ctx.Err() == nil {
			p.failed(a, pairErr)
		}
		return
	}
	if a.ready.Phase == "direct" && a.ready.PunchVersion == natPunchVersion && a.ready.DirectOrder != directOrderICEFirst {
		// Keep ICE first even when the Worker cannot coordinate fallback.
		a.directExhausted = true
		if err = p.offerOrdinaryICE(a, cfg); err != nil {
			p.failed(a, err)
			return
		}
	}
	if a.ready.Phase == "direct" && a.ready.PunchVersion == natPunchVersion && a.ready.DirectOrder == directOrderICEFirst && a.ready.DirectStage == "punch" {
		resume := func() {}
		if a.ready.cacheEnabled() {
			resume = p.coordinator.prioritizeNATPunch()
		}
		punch, err = p.prepareNATPunch(a, platform, cfg)
		if err != nil {
			resume()
			p.failed(a, err)
			return
		}
		if punch != nil && (punch.mode == "ice" && !punch.refreshAtStart || punch.mode == "ordinary") {
			resume()
			a.directExhausted = true
			p.failed(a, fmt.Errorf("NAT evidence insufficient or prediction unsupported: local=%s/%s samples=%d (%s); peer=%s/%s samples=%d (%s)",
				punch.local.Status, punch.local.Type, punch.local.Samples, punch.local.Reason,
				punch.remote.Status, punch.remote.Type, punch.remote.Samples, punch.remote.Reason))
			return
		}
		if punch != nil && punch.mode != "cone" {
			started := time.Now()
			live, e := p.predictNATPunch(a, platform, cfg, punch)
			resume()
			if e == nil {
				owned = true
				p.serveICETransport(a, live, started)
				return
			}
			if a.ctx.Err() != nil {
				return
			}
			p.transportEvent(a, "punch_fallback", nil)
			a.directExhausted = true
			p.failed(a, e)
			return
		}
		resume()
	}
	network, err := newICENetwork(a.ctx, platform)
	if err != nil {
		p.failed(a, err)
		return
	}
	network.process = a.process
	if p.parallelParent.Load() != nil {
		network.allocation = p.coordinator.natAllocation
	}
	if punch != nil && punch.mode == "cone" {
		network.checkPace = newICECheckPacer()
	}
	urls := []*stun.URI{}
	for _, raw := range cfg.ICE.STUNURLs {
		u, e := stun.ParseURI(raw)
		if e == nil {
			urls = append(urls, u)
		}
	}
	kinds := []ice.CandidateType{ice.CandidateTypeHost, ice.CandidateTypeServerReflexive}
	servers, expires, relayState := p.coordinator.servers()
	if a.ready.Phase != "direct" {
		if cfg.TURN.Mode == "worker" && len(servers) == 0 {
			p.mu.Lock()
			if p.pending == a {
				p.stats.State = "waiting_credentials"
			}
			p.mu.Unlock()
			p.transportEvent(a, "waiting_credentials", nil)
		}
		servers, expires, relayState, err = p.coordinator.relayServers(a.ctx)
		if err != nil {
			var fault *Fault
			if cfg.ICE.RelayOnly || !errors.As(err, &fault) || fault.Code != "relay_credentials_unavailable" {
				p.failed(a, err)
				return
			}
			// TURN credentials are local to this device. Keep collecting host
			// and server-reflexive candidates so the peer can still nominate its
			// relay candidate against them in this shared generation.
			servers = nil
			expires = 0
		}
	}
	for _, server := range servers {
		a.diagnostics.addSecrets(server.Username, server.Credential)
	}
	relayURLs := selectRelayURLs(servers, a.ready.Phase)
	relayCount := len(relayURLs)
	urls = append(urls, relayURLs...)
	if relayCount > 0 {
		kinds = append(kinds, ice.CandidateTypeRelay)
	}
	if relayCount == 0 && cfg.ICE.RelayOnly {
		p.failed(a, &Fault{Code: "relay_unavailable", Message: "此阶段没有可用的中继服务器"})
		return
	}
	// A relay phase is shared by both ends and one TURN leg is enough: the
	// peer's allocation pairs with our direct candidates. Without a local URL
	// for this phase, join with host/srflx candidates and keep the generation
	// open for the peer's relay candidate. The phase ends early only once the
	// peer's gathered set proves it holds no relay candidate either, so an end
	// that cannot use a phase never cancels the peer's attempt in it.
	waitForPeerRelay := a.ready.Phase != "direct" && relayCount == 0
	if cfg.ICE.RelayOnly {
		kinds = []ice.CandidateType{ice.CandidateTypeRelay}
	}
	// Credentials have their own wait budget. Announce checking and measure
	// connection time only after that wait, before gathering opens sockets.
	p.mu.Lock()
	if p.pending == a {
		p.stats.State = "connecting"
	}
	p.mu.Unlock()
	started := time.Now()
	a.processStep("ice", "收集候选并开始 ICE 检查", 0, 0)
	p.transportEvent(a, "checking", nil)
	logger := a.diagnostics
	allow := stringSet(cfg.ICE.InterfaceAllowlist)
	controlling := a.ready.InitiatorID == p.coordinator.deviceID()
	relayPhase := a.ready.Phase != "direct"
	options := []ice.AgentOption{ice.WithNet(network), ice.WithUrls(urls), ice.WithNetworkTypes([]ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6}), ice.WithCandidateTypes(kinds), ice.WithMulticastDNSMode(ice.MulticastDNSModeDisabled), ice.WithLoggerFactory(logger), ice.WithSTUNGatherTimeout(cfg.ICE.GatherTimeout.Duration()), ice.WithKeepaliveInterval(10 * time.Second), ice.WithDisconnectedTimeout(20 * time.Second), ice.WithFailedTimeout(20 * time.Second), ice.WithInterfaceFilter(func(name string) bool {
		if len(allow) > 0 {
			return allow[name]
		}
		return !isDefaultExcludedInterface(name)
	}), ice.WithIPFilter(func(ip net.IP) bool {
		return !ip.IsUnspecified() && !ip.IsMulticast() && !ip.IsLinkLocalUnicast() && (cfg.ICE.IncludeLoopback || !ip.IsLoopback())
	})}
	if relayPhase {
		// Give single-leg (asymmetric) pairs time to succeed before any
		// relay-involving pair may be nominated; see relayNominationWait.
		options = append(options, ice.WithRelayAcceptanceMinWait(relayNominationWait))
	}
	if cfg.ICE.IncludeLoopback {
		options = append(options, ice.WithIncludeLoopback())
	}
	options = append(options, iceCheckOptions(iceAttemptTimeout(cfg.ICE, a.ready.Phase))...)
	if a.ready.Phase == "relay_tls" || a.ready.Phase == "relay_tls_443" || a.ready.Phase == "relay_tcp" || a.ready.Phase == "relay_tcp_80" {
		options = append(options, ice.WithTURNTransportProtocols([]ice.NetworkType{ice.NetworkTypeTCP4, ice.NetworkTypeTCP6}))
	} else {
		options = append(options, ice.WithTURNTransportProtocols([]ice.NetworkType{ice.NetworkTypeUDP4, ice.NetworkTypeUDP6}))
	}
	agent, err := newICEAgent(options...)
	if err != nil {
		p.failed(a, err)
		return
	}
	defer func() {
		if !owned {
			a.cancel()
			_ = agent.Close()
		}
	}()
	fail := func(err error) {
		select {
		case a.failed <- err:
		default:
		}
	}
	_ = agent.OnConnectionStateChange(func(state ice.ConnectionState) {
		a.process.record(NATPunchProcessEvent{Kind: "ice_state", Title: "ICE 状态更新", Detail: state.String()})
		if state == ice.ConnectionStateFailed {
			fail(errors.New("ICE connectivity failed"))
		}
	})
	var localCount int
	var localMu sync.Mutex
	localGathered := make(chan struct{})
	var gatheredOnce sync.Once
	var mapper *icePortMapper
	if a.ready.Phase == "direct" && cfg.ICE.PortMapping != "off" {
		mapper = newICEPortMapper(a.ctx, platform, func(snapshot nat.MappingSnapshot) {
			p.mu.Lock()
			if p.ready.TransportGeneration == a.ready.TransportGeneration {
				p.stats.PortMapping = snapshot
			}
			p.mu.Unlock()
		}, func() { p.portMappingChanged(a) })
		defer mapper.close()
	}
	publishCandidate := func(candidate ice.Candidate) {
		m := signalMessage("ice_candidate")
		m.TransportID = a.ready.TransportID
		m.TransportGeneration = a.ready.TransportGeneration
		m.ToPeerID = a.ready.PeerDevice
		if candidate == nil {
			a.process.record(NATPunchProcessEvent{Kind: "candidate_end", Title: "本机候选收集完成"})
			m.EndOfCandidates = true
			gatheredOnce.Do(func() { close(localGathered) })
		} else {
			localMu.Lock()
			localCount++
			n := localCount
			localMu.Unlock()
			if n > maxICECandidates {
				return
			}
			m.ICECandidate = candidate.Marshal()
			a.process.record(NATPunchProcessEvent{Kind: "candidate_local", Title: "发现本机候选",
				SocketID:     a.process.socketAddressID(candidateSocket(candidate)),
				LocalAddress: net.JoinHostPort(candidate.Address(), fmt.Sprint(candidate.Port())), AddressSource: "ice_candidate", Detail: candidate.Type().String()})
			if candidate.Type() == ice.CandidateTypeServerReflexive {
				a.process.record(NATPunchProcessEvent{Kind: "mapped", Title: "ICE 收集到公网映射候选",
					SocketID:      a.process.socketAddressID(candidateSocket(candidate)),
					MappedAddress: net.JoinHostPort(candidate.Address(), fmt.Sprint(candidate.Port())), AddressSource: "ice_candidate"})
			}
			p.mu.Lock()
			if p.pending == a {
				p.stats.LocalCandidates = n
			}
			p.mu.Unlock()
		}
		if e := p.coordinator.send(m); e != nil {
			fail(e)
		}
	}
	_ = agent.OnCandidate(func(candidate ice.Candidate) {
		// The port mapper below also synthesizes srflx candidates. Only the
		// agent's own IPv4 STUN observations can identify an Internet exit.
		if candidate != nil && a.ready.DirectStage == "ice" && candidate.Type() == ice.CandidateTypeServerReflexive && candidate.NetworkType() == ice.NetworkTypeUDP4 {
			exit := natExit{ip: candidate.Address()}
			if related := candidate.RelatedAddress(); related != nil {
				exit.local = related.Address
			}
			p.mu.Lock()
			if p.pending == a && len(p.iceExits) < maxICECandidates {
				p.iceExits = append(p.iceExits, exit)
			}
			p.mu.Unlock()
		}
		publishCandidate(candidate)
		if mapper != nil {
			if mapped := mapper.candidate(candidate); mapped != nil {
				publishCandidate(mapped)
			}
		}
	})
	_ = agent.OnSelectedCandidatePairChange(func(local, remote ice.Candidate) {
		a.process.record(NATPunchProcessEvent{Kind: "ice_selected", Title: "ICE 选中候选对",
			SocketID:      a.process.socketAddressID(candidateSocket(local)),
			LocalAddress:  net.JoinHostPort(local.Address(), fmt.Sprint(local.Port())),
			RemoteAddress: net.JoinHostPort(remote.Address(), fmt.Sprint(remote.Port())), AddressSource: "ice_candidate"})
		p.mu.Lock()
		if p.ready.TransportGeneration != a.ready.TransportGeneration {
			p.mu.Unlock()
			return
		}
		selectedICEPair(&p.stats, local, remote)
		active := p.active != nil && p.active.ready.TransportGeneration == a.ready.TransportGeneration
		p.mu.Unlock()
		if active {
			p.stateChanged()
		}
	})
	ufrag, pwd, err := agent.GetLocalUserCredentials()
	if err != nil {
		p.failed(a, err)
		return
	}
	a.diagnostics.addSecrets(ufrag, pwd)
	description := signalMessage("ice_description")
	description.TransportID = a.ready.TransportID
	description.TransportGeneration = a.ready.TransportGeneration
	description.ToPeerID = a.ready.PeerDevice
	description.Ufrag = ufrag
	description.Pwd = pwd
	if err = p.coordinator.send(description); err != nil {
		p.failed(a, err)
		return
	}
	if err = agent.GatherCandidates(); err != nil {
		p.failed(a, err)
		return
	}
	remoteCredentials := make(chan iceSignalMessage, 1)
	peerStarted := make(chan struct{}, 1)
	eventCtx, stopEvents := context.WithCancel(a.ctx)
	defer stopEvents()
	eventsDone := make(chan struct{})
	remoteGathered := make(chan struct{})
	var remoteRelay atomic.Bool
	go func() {
		defer close(eventsDone)
		described := false
		var oldUfrag, oldPwd string
		early := []ice.Candidate{}
		remoteCount := 0
		seen := map[string]bool{}
		for {
			select {
			case <-eventCtx.Done():
				return
			case m := <-a.events:
				if m.Type == "nat_punch" && m.Punch != nil && m.Punch.Kind == "ice_start" {
					select {
					case peerStarted <- struct{}{}:
					default:
					}
				}
				if m.Type == "ice_description" {
					if len(m.Ufrag) < 4 || len(m.Ufrag) > 256 || len(m.Pwd) < 22 || len(m.Pwd) > 256 {
						fail(errors.New("invalid ICE description"))
						return
					}
					if described {
						if oldUfrag != m.Ufrag || oldPwd != m.Pwd {
							fail(errors.New("ICE credentials changed within generation"))
						}
						continue
					}
					a.diagnostics.addSecrets(m.Ufrag, m.Pwd)
					described = true
					oldUfrag, oldPwd = m.Ufrag, m.Pwd
					remoteCredentials <- m
					for _, candidate := range early {
						if e := agent.AddRemoteCandidate(candidate); e != nil {
							fail(e)
						}
					}
					early = nil
				} else if m.Type == "ice_candidate" && m.EndOfCandidates {
					select {
					case <-remoteGathered:
					default:
						close(remoteGathered)
					}
				} else if m.Type == "ice_candidate" {
					if seen[m.ICECandidate] {
						continue
					}
					seen[m.ICECandidate] = true
					remoteCount++
					if remoteCount > maxICECandidates || len(m.ICECandidate) > 2048 {
						fail(errors.New("ICE candidate limit"))
						return
					}
					candidate, e := ice.UnmarshalCandidate(m.ICECandidate)
					if e != nil || candidate.Component() != 1 {
						fail(errors.New("invalid ICE candidate"))
						return
					}
					a.process.record(NATPunchProcessEvent{Kind: "candidate_remote", Title: "收到对端候选",
						RemoteAddress: net.JoinHostPort(candidate.Address(), fmt.Sprint(candidate.Port())), AddressSource: "peer_reported", Detail: candidate.Type().String()})
					if candidate.Type() == ice.CandidateTypeRelay {
						remoteRelay.Store(true)
					}
					if a.ready.PeerRelayOnly && candidate.Type() != ice.CandidateTypeRelay {
						fail(&Fault{Code: "protocol_mismatch", Message: "仅中继对端发送了直连候选"})
						return
					}
					if described {
						if e = agent.AddRemoteCandidate(candidate); e != nil {
							fail(e)
						}
					} else {
						early = append(early, candidate)
					}
					p.mu.Lock()
					if p.pending == a {
						p.stats.RemoteCandidates = remoteCount
					}
					p.mu.Unlock()
				}
			}
		}
	}()
	defer func() { stopEvents(); <-eventsDone }()
	timeout := iceAttemptTimeout(cfg.ICE, a.ready.Phase)
	checkCtx, stopCheck := context.WithTimeout(a.ctx, timeout)
	defer stopCheck()
	var remote iceSignalMessage
	select {
	case <-checkCtx.Done():
		p.failed(a, checkCtx.Err())
		return
	case err = <-a.failed:
		p.failed(a, err)
		return
	case remote = <-remoteCredentials:
	}
	var conn *ice.Conn
	if punch != nil && punch.mode == "cone" && !controlling {
		select {
		case <-peerStarted:
		case <-checkCtx.Done():
			p.failed(a, checkCtx.Err())
			return
		case err = <-a.failed:
			p.failed(a, err)
			return
		}
	}
	if controlling {
		conn, err = agent.StartDial(remote.Ufrag, remote.Pwd)
	} else {
		conn, err = agent.StartAccept(remote.Ufrag, remote.Pwd)
	}
	if err != nil {
		p.failed(a, err)
		return
	}
	// Only an empty checklist can end the phase early. Failed pairs may still
	if punch != nil && punch.mode == "cone" && controlling {
		select {
		case <-network.checkPace.first:
		case <-checkCtx.Done():
			p.failed(a, checkCtx.Err())
			return
		case err = <-a.failed:
			p.failed(a, err)
			return
		}
		if err = p.sendNATPunch(a, natPunchSignal{Kind: "ice_start"}); err != nil {
			p.failed(a, err)
			return
		}
	}
	// receive delayed responses or checks after TURN permissions become ready.
	exhausted := make(chan error, 1)
	exhaustionCtx, stopExhaustion := context.WithCancel(checkCtx)
	defer stopExhaustion()
	go func() {
		select {
		case <-exhaustionCtx.Done():
			return
		case <-localGathered:
		}
		select {
		case <-exhaustionCtx.Done():
			return
		case <-remoteGathered:
		}
		watchICEEmptyChecklist(exhaustionCtx, agent, func(err error) {
			select {
			case exhausted <- err:
			default:
			}
		})
	}()
	if waitForPeerRelay {
		// The peer's announced set is authoritative for this generation: with
		// no relay candidate on either side the phase can only rebuild the
		// direct attempt, so skip it instead of spending the relay budget.
		go func() {
			select {
			case <-exhaustionCtx.Done():
				return
			case <-remoteGathered:
			}
			if !remoteRelay.Load() && exhaustionCtx.Err() == nil {
				fail(&Fault{Code: "relay_unavailable", Message: "对端在本阶段也没有中继候选，继续下一条路径"})
			}
		}()
	}
	connected := make(chan error, 1)
	go func() { connected <- agent.AwaitConnect(checkCtx) }()
	select {
	case err = <-connected:
	case err = <-a.failed:
	case err = <-exhausted:
	}
	stopExhaustion()
	if err != nil {
		p.failed(a, err)
		return
	}
	packet := newICEPacketConn(conn)
	a.processStep("quic", "ICE 路径就绪，执行 QUIC 握手", 0, 0)
	var packetConn net.PacketConn = packet
	if !relayPhase {
		base := ""
		if pair, e := agent.GetSelectedCandidatePair(); e == nil && pair != nil {
			base = candidateSocket(pair.Local)
		}
		if sockets := network.socketsFor(base); len(sockets) > 0 {
			packetConn = &mtuProbingConn{icePacketConn: packet, sockets: sockets}
		}
	}
	quicTransport := &quic.Transport{Conn: packetConn}
	defer func() {
		if !owned {
			_ = quicTransport.Close()
			_ = packet.Close()
		}
	}()
	tlsConfig := p.coordinator.identity.Clone()
	tlsConfig.NextProtos = []string{holeALPN}
	tlsConfig.InsecureSkipVerify = true
	tlsConfig.ClientAuth = tls.RequireAnyClientCert
	var identityMismatch atomic.Bool
	tlsConfig.VerifyConnection = func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 {
			identityMismatch.Store(true)
			return &Fault{Code: "peer_identity_mismatch", Message: "对端未提供证书"}
		}
		sum := sha256.Sum256(state.PeerCertificates[0].Raw)
		if hex.EncodeToString(sum[:]) != a.ready.PeerFingerprint {
			identityMismatch.Store(true)
			return &Fault{Code: "peer_identity_mismatch", Message: "对端身份与协调服务记录不一致"}
		}
		return nil
	}
	qc := iceQUICConfig(a.ready.Phase)
	handshakeCtx, stopHandshake := context.WithTimeout(a.ctx, 10*time.Second)
	defer stopHandshake()
	var connection *quic.Conn
	if controlling {
		connection, err = quicTransport.Dial(handshakeCtx, packet.remote, tlsConfig, qc)
	} else {
		var listener *quic.Listener
		listener, err = quicTransport.Listen(tlsConfig, qc)
		if err == nil {
			connection, err = listener.Accept(handshakeCtx)
		}
	}
	if err != nil {
		if identityMismatch.Load() {
			err = &Fault{Code: "peer_identity_mismatch", Message: "对端身份校验未通过"}
		}
		p.failed(a, err)
		return
	}
	datagrams := connection.ConnectionState().SupportsDatagrams
	if !datagrams.Local || !datagrams.Remote {
		_ = connection.CloseWithError(1, "DATAGRAM required")
		p.failed(a, &Fault{Code: "protocol_mismatch", Message: "对端未启用 QUIC 数据报"})
		return
	}
	a.process.record(NATPunchProcessEvent{Kind: "quic_established", Title: "QUIC 握手与对端身份校验通过", Validation: "authenticated"})
	selectedPair, selectedPairErr := agent.GetSelectedCandidatePair()
	if a.ready.RelayRequired && (selectedPairErr != nil || selectedPair == nil || relayLegs(selectedPair.Local, selectedPair.Remote) == 0 || (cfg.ICE.RelayOnly && selectedPair.Local.Type() != ice.CandidateTypeRelay)) {
		_ = connection.CloseWithError(1, "relay required")
		p.failed(a, &Fault{Code: "protocol_mismatch", Message: "选中的路径不符合仅中继约束"})
		return
	}
	if selectedPairErr == nil && selectedPair != nil {
		p.mu.Lock()
		if p.pending == a {
			selectedICEPair(&p.stats, selectedPair.Local, selectedPair.Remote)
		}
		p.mu.Unlock()
	}
	a.processStep("mux", "协商设备身份与业务通道", 0, 0)
	mux, err := newMuxPeer(a.ctx, p, connection, a.ready)
	if err != nil {
		_ = connection.CloseWithError(1, "mux negotiation failed")
		p.failed(a, err)
		return
	}
	if selectedPairErr == nil && selectedPair != nil {
		a.process.selectedID(a.process.socketAddressID(candidateSocket(selectedPair.Local)), "", connection.RemoteAddr().String(), 0)
	}
	// Only the selected local relay allocation depends on these credentials.
	// A direct path (or a relay used only by the remote peer) must not restart
	// simply because an unrelated TURN credential was refreshed.
	usedExpires := int64(0)
	if pair, e := agent.GetSelectedCandidatePair(); e == nil && pair != nil && pair.Local.Type() == ice.CandidateTypeRelay {
		usedExpires = expires
	}
	live := &liveICETransport{ready: a.ready, mux: mux, agent: agent, connection: conn, packet: packet, quic: quicTransport, session: connection, cancel: a.cancel, expires: usedExpires}
	p.mu.Lock()
	if p.pending == a {
		applyICEPeerObservation(&p.stats, mux.observedLocalAddress)
	}
	p.stats.RelayState = relayState
	p.stats.TURNExpiresAt = expires
	p.mu.Unlock()
	owned = true
	p.serveICETransport(a, live, started)
}

// All direct and ICE paths enter the same per-device mux and lifecycle.
func (p *icePeer) serveICETransport(a *iceAttempt, live *liveICETransport, started time.Time) {
	mux := live.mux
	if a.ready.UpgradeProbe {
		if err := p.prepareUpgrade(a, live); err != nil {
			// Report before closing: close cancels the attempt context.
			p.failed(a, err)
			live.close()
			return
		}
	}
	activation := p.activationMutex()
	activation.Lock()
	p.mu.Lock()
	if p.pending != a || p.closed {
		p.mu.Unlock()
		activation.Unlock()
		live.close()
		return
	}
	old := p.active
	live.pathType = p.stats.PathType
	p.active = live
	if a.ready.UpgradeProbe {
		p.retiring = old
	}
	p.pending = nil
	p.stats.State = "active"
	p.stats.Error = nil
	p.stats.ConnectMS = time.Since(started).Milliseconds()
	p.upgradeFailures = 0
	p.nextUpgrade = time.Now().Add(upgradeInitialDelay)
	p.mu.Unlock()
	if a.cache == nil && live.pathType == "direct" && a.ready.Profile == ProfileICE {
		p.coordinator.natMu.Lock()
		needed := (p.coordinator.natDeferProbe && p.coordinator.natSnapshot.ProbedAt == "") || p.coordinator.natProbeRunning || p.coordinator.natProbeRequested
		p.coordinator.natMu.Unlock()
		if needed {
			p.coordinator.requestNATProbeForConnection(a.process)
		}
	}
	p.coordinator.natConnectionEstablished()
	selected := p.installParallelRelay(live)
	if selected && mux.roomEnabled {
		p.coordinator.room.attach(mux)
	}
	activation.Unlock()
	a.processStep("connected", "业务线路已建立", 0, 0)
	a.process.finish("connected", "业务通道已就绪")
	mux.syncMappings()
	if selected && live.pathType == "direct" && a.networkEpoch == p.coordinator.networkEpoch.Load() {
		p.persistPair(a, live)
	}
	if old != nil && !a.ready.UpgradeProbe {
		old.close()
	}
	p.stateChanged()
	status := signalMessage("transport_established")
	status.TransportID = a.ready.TransportID
	status.TransportGeneration = a.ready.TransportGeneration
	status.PathType = live.pathType
	status.PairSuccess = a.pairSuccess
	if selected && live.pathType == "direct" && a.networkEpoch == p.coordinator.networkEpoch.Load() {
		status.PunchSuccess = a.punchSuccess
	}
	_ = p.coordinator.send(status)
	var failure error
	select {
	case <-mux.ctx.Done():
		failure = context.Cause(mux.ctx)
	case <-a.ctx.Done():
		failure = context.Cause(a.ctx)
	case failure = <-a.failed:
	}
	// Peer Relay's watcher cancels the inner mux with the original signaling
	// fault. Preserve it even when cancellation wins the select above.
	if cause := context.Cause(mux.ctx); a.ready.Phase == "peer_relay" && cause != nil && !errors.Is(cause, context.Canceled) {
		failure = cause
	}
	var fault *Fault
	if failure != nil {
		fault = classifyError(failure)
	}
	fatal := a.ready.Phase == "peer_relay" && fault != nil && terminalTransportFault(fault)
	live.close()
	if a.ready.Voice {
		if voice := p.coordinator.voiceRuntimePtr(); voice != nil {
			voice.unbindPeer(a.ready.PeerDevice, mux)
		}
	}
	p.mu.Lock()
	current := p.active == live
	currentReady := p.ready
	fatal = fatal && p.ready.TransportGeneration == a.ready.TransportGeneration
	if current {
		p.active = nil
		p.stats.State = "reconnecting"
		p.stats.RTTMS = 0
		if fatal {
			p.terminal = true
			p.stats.State, p.stats.Error = "error", fault
		}
	}
	p.mu.Unlock()
	if current {
		current = p.lostParallelRelay(live)
	}
	if current && p.ctx.Err() == nil {
		p.stateChanged()
		if currentReady.UpgradeProbe || currentReady.UpgradeIdle {
			request := signalMessage("transport_restart")
			request.TransportID, request.ExpectedGeneration = currentReady.TransportID, currentReady.TransportGeneration
			request.Reason = "upgrade_path_lost"
			_ = p.coordinator.send(request)
		} else if fatal {
			p.transportEvent(a, "error", fault)
			report := signalMessage("transport_failed")
			report.TransportID, report.TransportGeneration = a.ready.TransportID, a.ready.TransportGeneration
			report.Code = fault.Code
			_ = p.coordinator.send(report)
		} else if currentReady.Phase == "peer_relay" {
			p.restartWithRoundFrom(currentReady, currentReady.RelayRound, "", "peer_relay_failed", nil)
		} else {
			p.restartFrom(currentReady, "direct", "path_lost")
		}
	}
}
func (p *icePeer) maintain() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			if p.parallelParent.Load() == nil {
				p.publishNAT()
			}
			p.probeUpgrade(time.Now())
			p.mu.Lock()
			active := p.active
			lease := p.ready.LeaseUntil
			pending := p.pending
			terminal := p.terminal
			ready := p.ready
			relay := p.parallelRelay
			p.mu.Unlock()
			if active != nil {
				if !ready.localAuthorization() && lease <= time.Now().UnixMilli() {
					active.close()
					continue
				}
				active.mux.syncMappings()
				_, expires, _ := p.coordinator.servers()
				refresh := active.mux.owner == p && active.expires > 0 && expires > active.expires && pending == nil
				if parent := p.parallelParent.Load(); refresh && parent != nil {
					parent.mu.Lock()
					refresh = parent.pending == nil && !parent.ready.UpgradeCommit
					parent.mu.Unlock()
				}
				if refresh {
					// Keep the current signaling generation, but renew the
					// active relay round rather than the upgrade candidate's.
					p.restartWithRoundFrom(ready, active.ready.RelayRound, active.ready.Phase, "turn_refresh", nil)
				}
			} else if pending == nil && relay == nil && !terminal && !ready.RoomControl {
				p.restartFrom(ready, "direct", "retry")
			}
		}
	}
}
func (p *icePeer) snapshot() PeerTransportSnapshot {
	p.mu.Lock()
	s := p.stats
	s.ObservedLocalAddress = ""
	s.PunchDiagnostics = append([]NATPunchDiagnostic(nil), s.PunchDiagnostics...)
	active := p.active
	pending := p.pending
	relay := p.parallelRelay
	online := p.online
	if s.Error != nil {
		f := *s.Error
		s.Error = &f
	}
	p.mu.Unlock()
	if relay != nil && (active == nil || active.mux.owner == relay) {
		base := relay.snapshot()
		base.PeerNAT = s.PeerNAT.Current()
		base.PunchDiagnostics = s.PunchDiagnostics
		if pending != nil {
			base.PendingPhase = pending.ready.Phase
			base.Error = nil
			base.State = "connecting"
			if active != nil && active.mux.ctx.Err() == nil {
				base.State = "switching"
			}
		}
		if !online {
			base.State = "paused"
			base.ObservedLocalAddress = ""
		}
		return base
	}
	s.LocalNAT = p.coordinator.localNAT()
	s.PeerNAT = s.PeerNAT.Current()
	if active != nil && active.mux.ctx.Err() == nil {
		s.State = "active"
		if !online {
			s.State = "paused"
		}
		if pending != nil {
			s.State = "switching"
		}
		if active.pathType != "" {
			s.PathType = active.pathType
		}
		s.Generation = active.ready.TransportGeneration
		s.Phase = active.ready.Phase
		s.RelayPolicy = active.ready.RelayPolicy
		if active.ready.Hole != nil {
			s.RelayDevice, s.RelayEndpoint = active.ready.Hole.Device, active.ready.Hole.Endpoint
		} else if active.ready.PeerRelay != nil {
			s.RelayDevice, s.RelayEndpoint = active.ready.PeerRelay.Device, ""
		} else {
			s.RelayDevice, s.RelayEndpoint = "", ""
		}
		if pending != nil {
			s.PendingPhase = pending.ready.Phase
		}
		if active.agent != nil {
			if pair, err := active.agent.GetSelectedCandidatePair(); err == nil && pair != nil {
				// selectedICEPair refreshes the pair-derived fields. The remote TURN
				// access protocol comes from the mux hello and is not present in ICE
				// SDP, so preserve that separately reported value.
				remoteRelayProtocol := s.RemoteRelayProtocol
				selectedICEPair(&s, pair.Local, pair.Remote)
				s.RemoteRelayProtocol = remoteRelayProtocol
			}
			s.CandidatePairs = candidatePairSnapshots(active.agent)
		}
		// Refresh from this active transport, never from a pending generation.
		// This also covers fixed endpoints and predictive punching without ICE.
		if online {
			applyPeerObservation(&s, active.mux.observedLocalAddress)
			if active.hole != nil {
				s.ObservedLocalAddress = active.hole.localObservation()
				if s.ObservedLocalAddress != "" {
					s.LocalAddress = s.ObservedLocalAddress
				}
			}
		}
		if active.session != nil {
			// All paths report the end-to-end QUIC RTT, including ICE and TURN.
			stats := active.session.ConnectionStats()
			s.RTTMS = quicRTTMilliseconds(stats.SmoothedRTT)
			if active.agent == nil {
				s.BytesSent, s.BytesReceived = stats.BytesSent, stats.BytesReceived
			}
			s.DatagramLimit = datagramLimit(active.session)
		}
		if active.connection != nil {
			s.BytesSent = active.connection.BytesSent()
			s.BytesReceived = active.connection.BytesReceived()
		}
		s.DroppedDatagrams = active.mux.dropped.Load()
		s.SendLoss = active.mux.sendLoss.snapshot()
		s.ReceiveLoss, s.QUICLoss = active.mux.metrics.lossSnapshot(time.Now(), s.SendLoss)
		s.Bandwidth = active.mux.metrics.bandwidthSnapshot()
		active.mux.mu.Lock()
		s.ActiveChannels = 0
		for _, channel := range active.mux.channels {
			if channel.ready.Load() && channel.ctx.Err() == nil {
				s.ActiveChannels++
			}
		}
		active.mux.mu.Unlock()
	}
	_, expires, state := p.coordinator.servers()
	if s.Profile == ProfileFixed || s.Phase == "hole" || s.Phase == "peer_relay" {
		expires, state = 0, ""
		if s.Phase == "hole" || s.Phase == "peer_relay" {
			state = s.State
		}
	}
	s.RelayState = state
	s.TURNExpiresAt = expires
	return s
}
func (p *icePeer) close() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.online = false
	p.stats.State = "closed"
	pending, active, retiring := p.pending, p.active, p.retiring
	relay := p.parallelRelay
	p.parallelRelay = nil
	p.retiring = nil
	p.mu.Unlock()
	p.cancel()
	if relay != nil {
		relay.close()
	}
	if pending != nil {
		pending.cancel()
	}
	if active != nil {
		active.close()
	}
	if retiring != nil {
		retiring.close()
	}
	p.workers.Wait()
	p.stateChanged()
}

func (p *icePeer) renewLease(lease transportLease) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed && p.online && lease.Generation == p.ready.TransportGeneration && lease.Until > p.ready.LeaseUntil {
		p.ready.LeaseUntil = lease.Until
		p.stats.LeaseUntil = lease.Until
	}
}
