package core

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mendsec/cpace"
)

// This names the complete wire profile, including CPace draft-21, its explicit
// key confirmation, UTF-8 password input, transcript binding and signal envelopes.
const peerAuthMode = "pake-cpace-v1"
const peerAuthLimit = 32
const peerAuthTimeout = 20 * time.Second
const peerDeclarationLimit = 32 * 1024

// Hash variable-length mapping addresses instead of repeating the complete
// configuration (including discovery metadata) in every signed declaration.
type peerMappingPermission struct {
	ID   string `json:"id"`
	Hash string `json:"hash"`
}

type peerMemberDeclaration struct {
	AuthMode        string                  `json:"auth_mode"`
	DeviceName      string                  `json:"device_name"`
	RuntimeID       string                  `json:"runtime_id"`
	CertFingerprint string                  `json:"cert_fingerprint"`
	MemberRevision  uint64                  `json:"member_revision,string"`
	TransportEpoch  uint64                  `json:"transport_epoch,string"`
	CoreVersion     string                  `json:"core_version"`
	RelayOnly       bool                    `json:"relay_only,omitempty"`
	HoleDevice      string                  `json:"hole_device,omitempty"`
	HoleServe       *RelayServeConfig       `json:"hole_serve,omitempty"`
	FixedEndpoint   string                  `json:"fixed_endpoint,omitempty"`
	Voice           bool                    `json:"voice,omitempty"`
	VoiceGroup      string                  `json:"voice_group,omitempty"`
	VoiceServer     string                  `json:"voice_server,omitempty"`
	Provide         []peerMappingPermission `json:"provide"`
	Consume         []peerMappingPermission `json:"consume"`
}

func mappingPermissionHash(kind string, value any) string {
	body, _ := json.Marshal(value)
	h := sha256.Sum256(append([]byte(peerAuthMode+":"+kind+":"), body...))
	return base64.StdEncoding.EncodeToString(h[:])
}

type peerAuthIdentity struct {
	Device      string `json:"device"`
	Runtime     string `json:"runtime"`
	Fingerprint string `json:"fingerprint"`
}

func (i peerAuthIdentity) valid() bool {
	_, r := parseSessionID(i.Runtime)
	f, e := hex.DecodeString(i.Fingerprint)
	return validDeviceName(i.Device) && r == nil && e == nil && len(f) == 32 && i.Fingerprint == hex.EncodeToString(f)
}

type peerAuthMessage struct {
	From    peerAuthIdentity `json:"from"`
	To      peerAuthIdentity `json:"to"`
	Session string           `json:"session"`
	Stage   string           `json:"stage"`
	Data    []byte           `json:"data,omitempty"`
}

type peerSignalProof struct {
	Session  string `json:"session"`
	Sequence uint64 `json:"sequence,string"`
	Body     []byte `json:"body"`
	MAC      []byte `json:"mac"`
}

type peerAuthState struct {
	peer               peerAuthIdentity
	session            string
	request            string
	previous           *peerAuthState
	initiator          *cpace.Initiator
	responder          *cpace.Responder
	key                []byte
	confirmed          bool
	failure            *Fault
	created, sent      time.Time
	last               *peerAuthMessage
	sequence, received uint64
	seen               map[uint64]bool
	declaration        *roomFrame
	member             peerMemberDeclaration
	discovery          *roomFrame
	services           peerDiscoveryDeclaration
}

// Keep the confirmed identity usable while a replacement exchange is pending.
func (s *peerAuthState) authenticated() *peerAuthState {
	if s == nil || s.confirmed {
		return s
	}
	return s.previous
}

type peerDiscoveryDeclaration struct {
	Revision uint64                 `json:"revision,string"`
	Services []ServiceAdvertisement `json:"services"`
}

type peerRelayAuthBinding struct {
	states  [2]*peerAuthState
	message iceSignalMessage
	created time.Time
}

type peerAuthentication struct {
	owner     *iceCoordinator
	local     peerAuthIdentity
	room      string
	mu        sync.Mutex
	password  []byte
	states    map[peerAuthIdentity]*peerAuthState
	pending   map[string]iceSignalMessage
	pendingAt map[string]time.Time
	bindings  map[string]*peerAuthState
	bindingAt map[string]time.Time
	grants    map[string]peerRelayAuthBinding
	window    time.Time
	starts    int
	resync    bool
	revision  uint64
	lastFault string
}

func newPeerAuthentication(c *iceCoordinator) *peerAuthentication {
	r := c.request().Config
	return &peerAuthentication{owner: c, local: peerAuthIdentity{r.DeviceName, c.runtimeID, c.fingerprint}, room: r.Room,
		password: []byte(r.Token), states: map[peerAuthIdentity]*peerAuthState{},
		pending: map[string]iceSignalMessage{}, pendingAt: map[string]time.Time{}, bindings: map[string]*peerAuthState{}, bindingAt: map[string]time.Time{}, grants: map[string]peerRelayAuthBinding{}}
}

func (a *peerAuthentication) config(peer peerAuthIdentity, session string) cpace.Config {
	left, right := a.local, peer
	if left.Device > right.Device {
		left, right = right, left
	}
	ci, _ := json.Marshal([]any{peerAuthMode, a.room, left, right})
	return cpace.Config{PRS: a.password, CI: ci, SID: []byte(session)}
}

func authTransportKey(m iceSignalMessage) string {
	return m.TransportID + "/" + strconv.FormatUint(m.TransportGeneration, 10)
}

func (a *peerAuthentication) budgetLocked(now time.Time) bool {
	if now.Sub(a.window) >= time.Minute {
		a.window = now
		a.starts = 0
	}
	if a.starts >= 32 {
		return false
	}
	active := 0
	for _, s := range a.states {
		if !s.confirmed && now.Sub(s.created) < peerAuthTimeout {
			active++
		}
	}
	if active >= 8 {
		return false
	}
	a.starts++
	return true
}

func (a *peerAuthentication) sendLocked(s *peerAuthState, stage string, data []byte) {
	m := &peerAuthMessage{From: a.local, To: s.peer, Session: s.session, Stage: stage, Data: data}
	s.last = m
	s.sent = time.Now()
	// Never acquire roomControl.mu from under auth.mu. A delegated endpoint
	// wakes its direct signal connection from run(), outside this lock.
	a.owner.mu.Lock()
	sink := a.owner.sink
	a.owner.mu.Unlock()
	if sink != nil {
		select {
		case sink.messages <- iceSignalMessage{SignalMessage: SignalMessage{Type: "peer_auth"}, ToPeerID: s.peer.Device, PeerAuth: m}:
		default:
		}
	}
}

func (a *peerAuthentication) startLocked(peer peerAuthIdentity) *peerAuthState {
	if !peer.valid() || peer.Device == a.local.Device {
		return nil
	}
	if s := a.states[peer]; s != nil {
		if active := s.authenticated(); active != nil {
			return active
		}
		if time.Since(s.created) < peerAuthTimeout {
			return s
		}
	}
	return a.beginLocked(peer)
}

func (a *peerAuthentication) beginLocked(peer peerAuthIdentity) *peerAuthState {
	if !a.makeRoomLocked(peer, time.Now()) {
		return nil
	}
	if !a.budgetLocked(time.Now()) {
		return nil
	}
	id, err := newSessionID()
	if err != nil {
		return nil
	}
	s := &peerAuthState{peer: peer, session: id.String(), created: time.Now(), seen: map[uint64]bool{}, previous: a.states[peer].authenticated()}
	if a.local.Device < peer.Device {
		var hello []byte
		s.initiator, hello, err = cpace.NewInitiator(a.config(peer, s.session))
		if err != nil {
			return nil
		}
		a.sendLocked(s, "hello", hello)
	} else {
		a.sendLocked(s, "request", nil)
	}
	a.states[peer] = s
	return s
}

func (a *peerAuthentication) boundLocked(s *peerAuthState) bool {
	for _, bound := range a.bindings {
		if bound == s || (s.previous != nil && bound == s.previous) {
			return true
		}
	}
	for _, bound := range a.grants {
		for _, state := range bound.states {
			if state == s || (s.previous != nil && state == s.previous) {
				return true
			}
		}
	}
	return false
}

func (a *peerAuthentication) makeRoomLocked(peer peerAuthIdentity, now time.Time) bool {
	for id, s := range a.states {
		if id != peer && id.Device == peer.Device && !a.boundLocked(s) && (s.confirmed || now.Sub(s.created) >= peerAuthTimeout) {
			delete(a.states, id)
		}
	}
	if a.states[peer] != nil || len(a.states) < peerAuthLimit {
		return true
	}
	var oldest *peerAuthState
	for _, s := range a.states {
		if !a.boundLocked(s) && (s.confirmed || now.Sub(s.created) >= peerAuthTimeout) && (oldest == nil || s.created.Before(oldest.created)) {
			oldest = s
		}
	}
	if oldest == nil {
		return false
	}
	delete(a.states, oldest.peer)
	return true
}

func (a *peerAuthentication) receive(m *peerAuthMessage) error {
	if m == nil || m.To != a.local || !m.From.valid() || m.From.Device == a.local.Device || len(m.Data) > 1024 {
		return nil
	}
	if _, err := parseSessionID(m.Session); err != nil {
		return nil
	}
	a.mu.Lock()
	s := a.states[m.From]
	if s != nil && s.previous != nil && s.previous.session == m.Session && m.Stage != "request" {
		s = s.previous
	}
	var err error
	var result cpace.Result
	completed := false
	switch m.Stage {
	case "request":
		if a.local.Device < m.From.Device {
			if s == nil || s.confirmed && s.request != m.Session || !s.confirmed && time.Since(s.created) >= peerAuthTimeout {
				s = a.beginLocked(m.From)
			}
			if s != nil && !s.confirmed {
				s.request = m.Session
				if s.last != nil && time.Since(s.sent) >= time.Second {
					a.sendLocked(s, s.last.Stage, s.last.Data)
				}
			}
		}
	case "hello":
		if a.local.Device < m.From.Device {
			break
		}
		if s != nil && s.session == m.Session {
			if s.last != nil && time.Since(s.sent) >= time.Second {
				a.sendLocked(s, s.last.Stage, s.last.Data)
			}
			break
		}
		if s != nil && s.responder != nil && time.Since(s.created) < peerAuthTimeout {
			break
		}
		// A locally requested response has already consumed its admission slot.
		requested := s != nil && s.last != nil && s.last.Stage == "request" && time.Since(s.created) < peerAuthTimeout
		if !requested && (!a.makeRoomLocked(m.From, time.Now()) || !a.budgetLocked(time.Now())) {
			break
		}
		var reply []byte
		responder, reply, e := cpace.NewResponder(a.config(m.From, m.Session), m.Data)
		err = e
		if err == nil {
			s = &peerAuthState{peer: m.From, session: m.Session, responder: responder, created: time.Now(), seen: map[uint64]bool{}, previous: s.authenticated()}
			a.states[m.From] = s
			a.sendLocked(s, "reply", reply)
		}
	case "reply":
		if s == nil || s.session != m.Session || s.initiator == nil || time.Since(s.created) > peerAuthTimeout {
			break
		}
		var confirm []byte
		confirm, result, err = s.initiator.Finish(m.Data)
		s.initiator = nil
		if err == nil {
			s.key, err = hkdf.Key(sha256.New, result.ISK, nil, peerAuthMode+":session", 32)
			if err == nil {
				a.sendLocked(s, "confirm", confirm)
			}
		}
	case "confirm":
		if s == nil || s.session != m.Session {
			break
		}
		if s.confirmed {
			if time.Since(s.sent) >= time.Second {
				a.sendLocked(s, "ack", authMAC(s.key, "ack", []byte(s.session)))
			}
			break
		}
		if s.responder == nil || time.Since(s.created) > peerAuthTimeout {
			break
		}
		result, err = s.responder.Finish(m.Data)
		s.responder = nil
		if err == nil {
			s.key, err = hkdf.Key(sha256.New, result.ISK, nil, peerAuthMode+":session", 32)
			if err == nil {
				s.confirmed = true
				completed = true
				a.sendLocked(s, "ack", authMAC(s.key, "ack", []byte(s.session)))
			}
		}
	case "ack":
		if s != nil && !s.confirmed && s.session == m.Session && len(s.key) == 32 && time.Since(s.created) < peerAuthTimeout && hmac.Equal(m.Data, authMAC(s.key, "ack", []byte(s.session))) {
			s.confirmed = true
			s.last = nil
			completed = true
		}
	}
	// A malformed new hello must not erase an already authenticated session:
	// live transport bindings may still refer to that state and its key.
	if err != nil && s != nil && !s.confirmed {
		s.failure = &Fault{Code: "peer_auth_failed", Message: "房间密码或端到端身份认证不一致"}
		s.last = nil
		s.initiator = nil
		s.responder = nil
		s.key = nil
	}
	var pending []iceSignalMessage
	if completed {
		s.failure = nil
		// Reauthentication rotates keys, not the signed identity's revision
		// history. Admissions during the exchange may have advanced it.
		if previous := s.previous; previous != nil {
			s.declaration, s.member = previous.declaration, previous.member
			s.discovery, s.services = previous.discovery, previous.services
		}
		s.previous = nil
		for _, ready := range a.pending {
			pending = append(pending, ready)
		}
	}
	a.mu.Unlock()
	if !a.owner.signalOnline() {
		a.owner.room.requireSignal(false)
	}
	if err != nil && a.owner.emit != nil {
		a.owner.emit(Event{Kind: "transport", State: "error", Peer: m.From.Device, Error: &Fault{Code: "peer_auth_failed", Message: "房间密码或端到端身份认证不一致"}})
	}
	var dispatchErr error
	for _, ready := range pending {
		// Complete admission and create the peer before the signaling reader
		// handles a description sent immediately after the ACK.
		if err := a.owner.handle(ready, a.owner.request(), a.owner.platform); err != nil && dispatchErr == nil {
			dispatchErr = err
		}
	}
	if completed {
		a.owner.room.authenticated(s.peer)
		a.owner.room.notify()
		// Replay descriptions which arrived before key confirmation. Replayed
		// proofs are only consumed once the receiving peer exists.
		a.mu.Lock()
		a.resync = true
		a.mu.Unlock()
		a.synchronize()
	}
	return dispatchErr
}

func (a *peerAuthentication) synchronize() {
	a.mu.Lock()
	needed := a.resync
	a.resync = false
	a.mu.Unlock()
	if !needed {
		return
	}
	if !a.owner.signalOnline() {
		a.owner.room.requireSignal(false)
	}
	if err := a.owner.send(signalMessage("transport_sync")); err != nil {
		a.mu.Lock()
		a.resync = true
		a.mu.Unlock()
	}
}

// Admission can fail before an icePeer exists. Keep that failure visible to
// snapshot-only hosts, without creating a transport or marking the engine dead.
// The existing bounded pending queue owns its lifetime: admission, revocation
// and expiry remove the notice along with the pending request.
func (a *peerAuthentication) pendingFault(now time.Time) *Fault {
	a.mu.Lock()
	defer a.mu.Unlock()
	var fault *Fault
	device, selected := "", ""
	for key, m := range a.pending {
		current := a.pendingFaultLocked(key, m, now)
		if current != nil && (fault == nil || m.PeerDevice < device || m.PeerDevice == device && key < selected) {
			current.Message = "设备 " + m.PeerDevice + "：" + current.Message
			fault, device, selected = current, m.PeerDevice, key
		}
	}
	return fault
}

func (a *peerAuthentication) pendingFaultLocked(key string, m iceSignalMessage, now time.Time) *Fault {
	s := a.states[peerAuthIdentity{m.PeerDevice, m.PeerRuntimeID, m.PeerFingerprint}]
	if s.authenticated() != nil {
		return nil
	}
	var fault *Fault
	if s != nil {
		fault = s.failure
	}
	if fault == nil && now.Sub(a.pendingAt[key]) >= peerAuthTimeout {
		fault = &Fault{Code: "peer_auth_timeout", Message: "等待对端完成身份认证超时"}
	}
	if fault == nil {
		return nil
	}
	copy := *fault
	return &copy
}

// Only queued transport requests have connection progress. Discovery and
// unsolicited PAKE exchanges must not create entries in the connection list.
func (a *peerAuthentication) pendingSnapshots(now time.Time) []PeerTransportSnapshot {
	a.mu.Lock()
	defer a.mu.Unlock()
	latest := map[string]PeerTransportSnapshot{}
	for key, m := range a.pending {
		if m.Type != "transport_ready" || m.TransportID == "" || m.PeerDevice == "" {
			continue
		}
		if old, exists := latest[m.TransportID]; exists && old.Generation >= m.TransportGeneration {
			continue
		}
		view := PeerTransportSnapshot{PeerID: m.PeerDevice, TransportID: m.TransportID, Generation: m.TransportGeneration,
			Profile: m.Profile, Voice: m.Voice, MappingCount: len(m.Mappings), State: "authenticating"}
		if view.Error = a.pendingFaultLocked(key, m, now); view.Error != nil {
			view.State = "error"
		}
		latest[m.TransportID] = view
	}
	views := make([]PeerTransportSnapshot, 0, len(latest))
	for _, view := range latest {
		views = append(views, view)
	}
	return views
}

func (a *peerAuthentication) enqueue(m iceSignalMessage) {
	select {
	case a.owner.room.notices <- m:
	default:
	}
}

func (a *peerAuthentication) run(ctx context.Context) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			a.retry(now)
		}
	}
}

func (a *peerAuthentication) retry(now time.Time) {
	live := map[string]bool{}
	for _, p := range a.owner.transportPeers() {
		p.mu.Lock()
		if !p.closed {
			live[authTransportKey(p.ready)] = true
			if p.pending != nil {
				live[authTransportKey(p.pending.ready)] = true
			}
			if p.active != nil {
				live[authTransportKey(p.active.ready)] = true
			}
			if p.retiring != nil {
				live[authTransportKey(p.retiring.ready)] = true
			}
		}
		p.mu.Unlock()
	}
	liveGrants := map[string]bool{}
	a.owner.fixedMu.Lock()
	if f := a.owner.fixed; f != nil && f.relay != nil {
		f.relay.mu.Lock()
		for _, route := range f.relay.order {
			if !route.expired(now) {
				liveGrants["hole_grant:"+route.id+"/"+strconv.FormatUint(route.generation, 10)] = true
			}
		}
		f.relay.mu.Unlock()
	}
	a.owner.fixedMu.Unlock()
	a.owner.peerRelayMu.Lock()
	for _, grant := range a.owner.peerRelayGrants {
		if grant.LocalManagement || grant.LeaseUntil > now.UnixMilli() {
			liveGrants["peer_relay_grant:"+grant.TransportID+"/"+strconv.FormatUint(grant.Generation, 10)] = true
		}
	}
	a.owner.peerRelayMu.Unlock()
	a.mu.Lock()
	for key := range a.bindings {
		if !live[key] && now.Sub(a.bindingAt[key]) > time.Minute {
			delete(a.bindings, key)
			delete(a.bindingAt, key)
		}
	}
	for key, bound := range a.grants {
		livePath := strings.HasPrefix(key, "hole_path:") && live[strings.TrimPrefix(key, "hole_path:")]
		if !liveGrants[key] && !livePath && now.Sub(bound.created) > time.Minute {
			delete(a.grants, key)
		}
	}
	for id, s := range a.states {
		if s.previous != nil && now.Sub(s.created) >= peerAuthTimeout {
			a.states[id] = s.previous
			s = s.previous
		}
		if !a.boundLocked(s) && (!s.confirmed && now.Sub(s.created) >= peerAuthTimeout || now.Sub(s.created) > 30*time.Minute) {
			delete(a.states, id)
		}
	}
	wake := false
	for _, s := range a.states {
		if !s.confirmed && s.last != nil && now.Sub(s.created) < peerAuthTimeout {
			wake = true
			if now.Sub(s.sent) >= 3*time.Second {
				a.sendLocked(s, s.last.Stage, s.last.Data)
			}
		}
	}
	var pending []iceSignalMessage
	for key, m := range a.pending {
		if now.Sub(a.pendingAt[key]) > 2*time.Minute {
			delete(a.pending, key)
			delete(a.pendingAt, key)
			a.resync = true
		} else {
			pending = append(pending, m)
		}
	}
	resync := a.resync
	a.mu.Unlock()
	if (wake || resync || len(pending) > 0) && !a.owner.signalOnline() {
		a.owner.room.requireSignal(false)
	}
	for _, m := range pending {
		a.enqueue(m)
	}
	a.synchronize()
	// Timeout may have no incoming packet/event. Wake event-driven hosts when
	// the pending failure changes so their snapshot reflects it too.
	fault := a.pendingFault(now)
	key := ""
	if fault != nil {
		key = fault.Error()
	}
	a.mu.Lock()
	changed := key != a.lastFault
	a.lastFault = key
	a.mu.Unlock()
	if changed && a.owner.emit != nil {
		a.owner.emit(Event{Kind: "transport", State: "changed", Error: fault})
	}
}

func (a *peerAuthentication) resumed() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.states {
		if !s.confirmed && s.last != nil && time.Since(s.created) < peerAuthTimeout {
			a.sendLocked(s, s.last.Stage, s.last.Data)
		}
	}
}

func authMAC(key []byte, purpose string, body []byte) []byte {
	derived, _ := hkdf.Key(sha256.New, key, nil, peerAuthMode+":"+purpose, 32)
	h := hmac.New(sha256.New, derived)
	h.Write(body)
	return h.Sum(nil)
}

func (a *peerAuthentication) declarations(m iceSignalMessage) (*roomFrame, *roomFrame) {
	a.mu.Lock()
	a.revision++
	m.MemberRevision = a.revision
	a.mu.Unlock()
	d := peerMemberDeclaration{AuthMode: peerAuthMode, DeviceName: m.DeviceName, RuntimeID: m.RuntimeID,
		CertFingerprint: m.CertFingerprint, MemberRevision: m.MemberRevision, TransportEpoch: m.TransportEpoch,
		CoreVersion: m.CoreVersion, RelayOnly: m.RelayOnly, HoleDevice: m.HoleDevice, HoleServe: m.HoleServe,
		FixedEndpoint: m.FixedEndpoint, Voice: m.Voice, VoiceGroup: m.VoiceGroup, VoiceServer: m.VoiceServer,
		Provide: []peerMappingPermission{}, Consume: []peerMappingPermission{}}
	for _, p := range m.Provide {
		d.Provide = append(d.Provide, peerMappingPermission{p.ID, mappingPermissionHash("provide", p.Service)})
	}
	for _, p := range m.Consume {
		d.Consume = append(d.Consume, peerMappingPermission{p.ID, mappingPermissionHash("consume", p.Expose)})
	}
	f, err := a.owner.room.makeFrame("declaration", d, "", "")
	if err != nil {
		return nil, nil
	}
	encoded, _ := json.Marshal(f)
	if len(encoded) > peerDeclarationLimit {
		return nil, nil
	}
	discovery, err := a.owner.room.makeFrame("discovery", peerDiscoveryDeclaration{m.MemberRevision, discoveryServices(m.Provide)}, "", "")
	if err != nil {
		return nil, nil
	}
	return &f, &discovery
}

func (a *peerAuthentication) declarationLocked(s *peerAuthState, f *roomFrame) bool {
	if f == nil || f.Room != a.room || f.Origin != s.peer.Device || f.Runtime != s.peer.Runtime || f.Kind != "declaration" || f.Target != "" {
		return false
	}
	if s.declaration != nil && *s.declaration == *f {
		return true
	}
	_, key, err := roomCertificate(f.Certificate, s.peer.Fingerprint)
	if err != nil || !verifyRoomFrame(key, *f) {
		return false
	}
	var m peerMemberDeclaration
	body, err := base64.StdEncoding.DecodeString(f.Body)
	encoded, _ := json.Marshal(f)
	if err != nil || len(encoded) > peerDeclarationLimit || json.Unmarshal(body, &m) != nil || m.AuthMode != peerAuthMode || m.DeviceName != s.peer.Device || m.RuntimeID != s.peer.Runtime || m.CertFingerprint != s.peer.Fingerprint || m.MemberRevision == 0 || m.MemberRevision <= s.member.MemberRevision || len(m.Provide) > 64 || len(m.Consume) > 64 {
		return false
	}
	copy := *f
	s.declaration = &copy
	s.member = m
	return true
}

// Ready messages remain hints until both the device and its declaration have
// been authenticated. In particular an unauthenticated replacement must never
// retire an already healthy peer or allocate a socket/TURN allocation.
func (a *peerAuthentication) authorize(m *iceSignalMessage) bool {
	a.mu.Lock()
	notify := false
	defer func() {
		a.mu.Unlock()
		if notify && a.owner.emit != nil {
			a.owner.emit(Event{Kind: "transport", State: "authenticating", Peer: m.PeerDevice,
				Profile: m.Profile, TransportGeneration: m.TransportGeneration})
		}
	}()
	k := authTransportKey(*m)
	if m.authRetry {
		latest, exists := a.pending[k]
		if !exists {
			return false
		}
		*m = latest
		m.authRetry = false
	}
	if len(m.Mappings) == 0 && !m.Voice && !m.RoomControl {
		return false
	}
	cfg := a.owner.request().Config
	if m.Voice && (!cfg.Voice.Enabled || cfg.Voice.Group != m.VoiceGroup || cfg.Voice.Server != m.VoiceServer ||
		(cfg.Voice.Server != "" && cfg.Voice.Server != a.local.Device && cfg.Voice.Server != m.PeerDevice)) {
		return false
	}
	for _, mapping := range m.Mappings {
		if !a.owner.allowed(mapping) {
			return false
		}
	}
	if _, ok := a.pending[k]; !ok {
		if len(a.pending) >= 64 {
			return false
		}
		a.pendingAt[k] = time.Now()
		notify = true
	}
	queued := *m
	queued.authRetry = true
	a.pending[k] = queued
	peer := peerAuthIdentity{m.PeerDevice, m.PeerRuntimeID, m.PeerFingerprint}
	s := a.startLocked(peer)
	if s == nil || !s.confirmed || !a.declarationLocked(s, m.PeerDeclaration) {
		return false
	}
	d := s.member
	if d.CoreVersion != m.PeerCoreVersion || d.RelayOnly != m.PeerRelayOnly {
		return false
	}
	for _, mapping := range m.Mappings {
		valid := false
		if mapping.Provider == peer.Device && mapping.Consumer == a.local.Device {
			for _, p := range d.Provide {
				if p.ID == mapping.ID && p.Hash == mappingPermissionHash("provide", mapping.Service) {
					valid = true
				}
			}
		} else if mapping.Consumer == peer.Device && mapping.Provider == a.local.Device {
			for _, p := range d.Consume {
				if p.ID == mapping.ID && p.Hash == mappingPermissionHash("consume", mapping.Expose) {
					valid = true
				}
			}
		}
		if !valid {
			return false
		}
	}
	if m.Voice && (!d.Voice || d.VoiceGroup != m.VoiceGroup || d.VoiceServer != m.VoiceServer) {
		return false
	}
	if m.Profile == ProfileFixed && m.ListenerID == peer.Device && m.FixedEndpoint != d.FixedEndpoint {
		return false
	}
	if m.Profile != ProfileFixed && (m.HoleDevice != cfg.Relay.Device || m.PeerHoleDevice != d.HoleDevice) {
		return false
	}
	if m.Hole != nil && m.Hole.Error == "" {
		f := m.RelayDeclaration
		if f == nil {
			return false
		}
		der, err := base64.StdEncoding.DecodeString(f.Certificate)
		if err != nil {
			return false
		}
		fp := sha256.Sum256(der)
		relay := a.startLocked(peerAuthIdentity{f.Origin, f.Runtime, hex.EncodeToString(fp[:])})
		if relay == nil || !relay.confirmed || !a.declarationLocked(relay, f) || relay.peer.Device != m.Hole.Device || relay.peer.Runtime != m.Hole.RelayRuntime || relay.member.TransportEpoch != m.Hole.RelayEpoch || relay.member.FixedEndpoint != m.Hole.Endpoint || relay.member.HoleServe == nil || !relay.member.HoleServe.Enabled {
			return false
		}
		g := *m.Hole
		g.localKeys, g.authSessions = [2][32]byte{}, [2]*peerAuthState{}
		side := 0
		if g.Devices[1] == a.local.Device {
			side = 1
		}
		if !a.deriveHoleKeyLocked(*m, &g, side, relay) {
			return false
		}
		m.Hole = &g
	}
	if a.bindings[k] == nil && len(a.bindings) >= 128 {
		return false
	}
	if m.Hole != nil && m.Hole.Error == "" {
		key := "hole_path:" + k
		if _, exists := a.grants[key]; !exists && len(a.grants) >= 256 {
			return false
		}
		a.grants[key] = peerRelayAuthBinding{m.Hole.authSessions, *m, time.Now()}
	}
	if a.bindings[k] != s {
		a.bindingAt[k] = time.Now()
	}
	a.bindings[k] = s
	m.authState = s
	delete(a.pending, k)
	delete(a.pendingAt, k)
	notify = false
	return true
}

// Authentication can advance while the Worker still replays the old generation.
// Request fresh ICE envelopes and a fresh Hole route rather than mix session
// keys with cached credentials or an already registered relay address.
func (p *icePeer) restartAuthentication(m iceSignalMessage) bool {
	p.mu.Lock()
	old := p.ready
	changed := old.TransportGeneration == m.TransportGeneration && old.authState != nil && old.authState != m.authState
	if old.TransportGeneration == m.TransportGeneration && old.Hole != nil && m.Hole != nil && m.Hole.Error == "" && old.Hole.AuthMode == peerAuthMode {
		changed = changed || old.Hole.localKeys != m.Hole.localKeys
	}
	if !changed || p.closed {
		p.mu.Unlock()
		return false
	}
	if p.pending != nil {
		p.pending.cancel()
		p.pending = nil
	}
	if p.requestedGeneration == m.TransportGeneration {
		p.mu.Unlock()
		return true
	}
	p.requestedGeneration = m.TransportGeneration
	p.mu.Unlock()
	request := signalMessage("transport_restart")
	request.TransportID, request.ExpectedGeneration = m.TransportID, m.TransportGeneration
	request.Phase, request.RelayRound, request.Reason = m.Phase, m.RelayRound, "peer_auth_changed"
	if m.RelayPairing == relayPairingAll {
		request.Phase = ""
	}
	if err := p.coordinator.send(request); err != nil {
		p.mu.Lock()
		if p.requestedGeneration == m.TransportGeneration {
			p.requestedGeneration = 0
		}
		p.mu.Unlock()
	}
	return true
}

func protectedPeerSignal(m iceSignalMessage) bool {
	switch m.Type {
	case "ice_description", "ice_candidate", "nat_status", "pair_cache":
		return true
	case "nat_punch":
		return m.Punch == nil || (m.Punch.Kind != "start_probe" && m.Punch.Kind != "start_ready")
	}
	return false
}

func (a *peerAuthentication) seal(m iceSignalMessage) (iceSignalMessage, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.bindings[authTransportKey(m)]
	if s == nil || !s.confirmed {
		return m, errors.New("peer is not PAKE authenticated")
	}
	m.PeerProof = nil
	m.PeerDevice = a.local.Device
	m.ToPeerID = s.peer.Device
	body, err := json.Marshal(m)
	if err != nil {
		return m, err
	}
	if len(body) > 32*1024 {
		return m, errors.New("authenticated signal exceeds 32 KiB")
	}
	s.sequence++
	p := &peerSignalProof{Session: s.session, Sequence: s.sequence, Body: body}
	p.MAC = signalProofMAC(s.key, a.local.Device, *p)
	m.PeerProof = p
	return m, nil
}

func signalProofMAC(key []byte, sender string, p peerSignalProof) []byte {
	body, _ := json.Marshal([]any{p.Session, p.Sequence, p.Body})
	return authMAC(key, "signal:"+sender, body)
}

func (a *peerAuthentication) open(m iceSignalMessage) (iceSignalMessage, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.bindings[authTransportKey(m)]
	if s == nil || !s.confirmed {
		return m, false
	}
	// Worker timing hints carry no address or authorization. Only retain the
	// scheduling fields; startNATPunch also checks its own fresh round nonce.
	if m.Type == "nat_punch" && m.Punch != nil && (m.Punch.Kind == "start_echo" || m.Punch.Kind == "go" && m.Punch.Nonce != "") && m.PeerProof == nil {
		p := m.Punch
		nonce, err := hex.DecodeString(p.Nonce)
		if err != nil || len(nonce) != 32 || p.DelayMS < 0 || p.DelayMS > natPunchMaxSignalRTT.Milliseconds()/2 {
			return m, false
		}
		return iceSignalMessage{SignalMessage: SignalMessage{Type: "nat_punch"}, TransportID: m.TransportID, TransportGeneration: m.TransportGeneration,
			Punch: &natPunchSignal{Kind: p.Kind, Round: p.Round, Trial: p.Trial, Nonce: p.Nonce, DelayMS: p.DelayMS}}, true
	}
	p := m.PeerProof
	if p == nil || p.Session != s.session || p.Sequence == 0 || len(p.Body) > 32*1024 || !hmac.Equal(p.MAC, signalProofMAC(s.key, s.peer.Device, *p)) || s.seen[p.Sequence] || p.Sequence < s.received && s.received-p.Sequence > 512 {
		return m, false
	}
	var inner iceSignalMessage
	if json.Unmarshal(p.Body, &inner) != nil || inner.Type != m.Type || inner.TransportID != m.TransportID || inner.TransportGeneration != m.TransportGeneration || inner.PeerDevice != s.peer.Device || inner.ToPeerID != a.local.Device || !protectedPeerSignal(inner) {
		return m, false
	}
	s.received = max(s.received, p.Sequence)
	s.seen[p.Sequence] = true
	for seq := range s.seen {
		if seq < s.received && s.received-seq > 512 {
			delete(s.seen, seq)
		}
	}
	return inner, true
}

func (a *peerAuthentication) trusted(device, runtime, fingerprint string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.states[peerAuthIdentity{device, runtime, fingerprint}].authenticated() != nil
}

func (a *peerAuthentication) connectionProof(m iceSignalMessage, state tls.ConnectionState, sender string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.bindings[authTransportKey(m)]
	if s == nil || !s.confirmed || s.peer != (peerAuthIdentity{m.PeerDevice, m.PeerRuntimeID, m.PeerFingerprint}) {
		return "", errors.New("missing PAKE connection authorization")
	}
	exporter, err := state.ExportKeyingMaterial("EXPORTER-Channel-Binding", nil, 32)
	if err != nil {
		return "", err
	}
	body, _ := json.Marshal([]any{s.session, m.TransportID, m.TransportGeneration, exporter})
	return base64.StdEncoding.EncodeToString(authMAC(s.key, "quic:"+sender, body)), nil
}

func (a *peerAuthentication) punchKey(m iceSignalMessage, first, second string) ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s := a.bindings[authTransportKey(m)]
	if s == nil || !s.confirmed || len(s.key) != 32 || s != m.authState {
		return nil, errors.New("missing PAKE punch authorization")
	}
	if first > second {
		first, second = second, first
	}
	info, _ := json.Marshal([]any{peerAuthMode + ":nat-punch", natPunchVersion, a.room, s.session,
		m.TransportID, m.TransportGeneration, first, second})
	return hkdf.Key(sha256.New, s.key, nil, string(info), 32)
}

// Discard unsigned directory metadata for authenticated peers; their original
// signed declarations, rather than the Worker's copy, supply service identities.
// Reading services never starts authentication.
func (a *peerAuthentication) memberServices(member voiceRoomMember) ([]ServiceAdvertisement, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if member.DeviceName == a.local.Device {
		return nil, false
	}
	s := a.states[peerAuthIdentity{member.DeviceName, member.RuntimeID, member.CertFingerprint}].authenticated()
	f := member.Declaration
	if s == nil || !s.confirmed || f == nil || f.Room != a.room || f.Origin != s.peer.Device || f.Runtime != s.peer.Runtime || f.Kind != "discovery" || f.Target != "" {
		return nil, false
	}
	if s.discovery != nil && *s.discovery == *f {
		return s.services.Services, true
	}
	d, ok := a.discoveryDeclaration(member)
	if !ok || d.Revision <= s.services.Revision {
		return nil, false
	}
	copy := *f
	s.discovery, s.services = &copy, d
	return d.Services, true
}

// A signed publication is only a discovery hint until PAKE confirms its owner.
func (a *peerAuthentication) requestServices(member voiceRoomMember) {
	peer := peerAuthIdentity{member.DeviceName, member.RuntimeID, member.CertFingerprint}
	if !peer.valid() || peer.Device == a.local.Device {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if s := a.states[peer]; s != nil && (s.authenticated() != nil || time.Since(s.created) < peerAuthTimeout) {
		return
	}
	d, ok := a.discoveryDeclaration(member)
	if !ok {
		return
	}
	for _, service := range d.Services {
		if service.Kind == "minecraft" {
			a.startLocked(peer)
			return
		}
	}
}

func (a *peerAuthentication) discoveryDeclaration(member voiceRoomMember) (peerDiscoveryDeclaration, bool) {
	f := member.Declaration
	if f == nil || f.Room != a.room || f.Origin != member.DeviceName || f.Runtime != member.RuntimeID || f.Kind != "discovery" || f.Target != "" {
		return peerDiscoveryDeclaration{}, false
	}
	_, key, err := roomCertificate(f.Certificate, member.CertFingerprint)
	if err != nil || !verifyRoomFrame(key, *f) {
		return peerDiscoveryDeclaration{}, false
	}
	var d peerDiscoveryDeclaration
	body, err := base64.StdEncoding.DecodeString(f.Body)
	if err != nil || len(body) > 4096 || json.Unmarshal(body, &d) != nil || !validServiceAdvertisements(d.Services) || d.Revision == 0 {
		return peerDiscoveryDeclaration{}, false
	}
	return d, true
}

func (a *peerAuthentication) forgetTransport(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, m := range a.pending {
		if m.TransportID == id {
			delete(a.pending, key)
			delete(a.pendingAt, key)
		}
	}
	for key := range a.bindings {
		if len(key) > len(id) && key[:len(id)+1] == id+"/" {
			delete(a.bindings, key)
			delete(a.bindingAt, key)
		}
	}
	for key, bound := range a.grants {
		if bound.message.TransportID == id {
			delete(a.grants, key)
		}
	}
}

func (a *peerAuthentication) forgetIdentityBindings(peer peerAuthIdentity) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, s := range a.bindings {
		if s.peer == peer {
			delete(a.bindings, key)
			delete(a.bindingAt, key)
		}
	}
	for key, bound := range a.grants {
		m := bound.message
		if m.Type == "transport_ready" && (peerAuthIdentity{m.PeerDevice, m.PeerRuntimeID, m.PeerFingerprint}) == peer {
			delete(a.grants, key)
		}
	}
}

func (a *peerAuthentication) discardGrant(kind, id string, generation uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, pending := range a.pending {
		if pending.Type == kind && pending.TransportID == id && pending.TransportGeneration <= generation {
			delete(a.pending, key)
			delete(a.pendingAt, key)
		}
	}
	for key, bound := range a.grants {
		if bound.message.Type == kind && bound.message.TransportID == id && bound.message.TransportGeneration <= generation {
			delete(a.grants, key)
		}
	}
}

func (a *peerAuthentication) deriveHoleKeyLocked(m iceSignalMessage, g *holeGrant, side int, s *peerAuthState) bool {
	if g.AuthMode != peerAuthMode || g.Keys != ([2]string{}) || !s.confirmed || len(s.key) != 32 || g.Generation != m.TransportGeneration {
		return false
	}
	endpoint, relay := a.local, s.peer
	if a.local.Device == g.Device {
		endpoint, relay = s.peer, a.local
	}
	if endpoint.Device != g.Devices[side] || endpoint.Runtime != g.Runtimes[side] || relay.Device != g.Device || relay.Runtime != g.RelayRuntime {
		return false
	}
	if a.local.Device == g.Device {
		if g.Epochs[side] != strconv.FormatUint(s.member.TransportEpoch, 10) || g.RelayEpoch != a.owner.networkEpoch.Load() {
			return false
		}
	} else if g.Epochs[side] != strconv.FormatUint(a.owner.networkEpoch.Load(), 10) {
		return false
	}
	info, _ := json.Marshal([]any{peerAuthMode + ":hole", a.room, m.TransportID, m.TransportGeneration, g.Route,
		g.Endpoint, g.Devices, g.Runtimes, g.Epochs, g.RelayEpoch, endpoint, relay, side, s.session})
	key, err := hkdf.Key(sha256.New, s.key, nil, string(info), 32)
	if err != nil {
		return false
	}
	copy(g.localKeys[side][:], key)
	g.authSessions[side] = s
	return true
}

func (a *peerAuthentication) authorizeRelayGrant(m *iceSignalMessage) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := m.Type + ":" + authTransportKey(*m)
	latest, exists := a.pending[key]
	if m.authRetry {
		if !exists {
			return false
		}
		*m = latest
		m.authRetry = false
	}
	if !exists {
		if len(a.pending) >= 64 {
			return false
		}
		a.pendingAt[key] = time.Now()
	}
	queued := *m
	queued.authRetry = true
	a.pending[key] = queued
	var devices, runtimes [2]string
	if m.Hole != nil {
		devices, runtimes = m.Hole.Devices, m.Hole.Runtimes
	} else if m.PeerRelay != nil {
		devices, runtimes = m.PeerRelay.Devices, m.PeerRelay.Runtimes
	} else {
		return false
	}
	if len(m.MemberDeclarations) != 2 {
		return false
	}
	valid := true
	selected := m.Hole == nil
	var states [2]*peerAuthState
	for i, f := range m.MemberDeclarations {
		if f.Origin != devices[i] || f.Runtime != runtimes[i] {
			return false
		}
		der, err := base64.StdEncoding.DecodeString(f.Certificate)
		if err != nil {
			return false
		}
		hash := sha256.Sum256(der)
		s := a.startLocked(peerAuthIdentity{f.Origin, f.Runtime, hex.EncodeToString(hash[:])})
		if s == nil || !s.confirmed || !a.declarationLocked(s, &f) {
			valid = false
			continue
		}
		states[i] = s
		if m.Hole != nil && s.member.HoleDevice == a.local.Device {
			selected = true
		}
	}
	if valid && selected {
		if _, exists := a.grants[key]; !exists && len(a.grants) >= 256 {
			return false
		}
		if m.Hole != nil {
			g := *m.Hole
			g.localKeys, g.authSessions = [2][32]byte{}, [2]*peerAuthState{}
			for side, s := range states {
				if !a.deriveHoleKeyLocked(*m, &g, side, s) {
					return false
				}
			}
			m.Hole = &g
		}
		a.grants[key] = peerRelayAuthBinding{states, *m, time.Now()}
		delete(a.pending, key)
		delete(a.pendingAt, key)
	}
	return valid && selected
}
