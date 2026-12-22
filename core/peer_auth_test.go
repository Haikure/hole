package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mendsec/cpace"
)

func TestPeerPAKEMalformedSignalKeepsConnection(t *testing.T) {
	received := make(chan string, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.Close()
		for _, raw := range []string{
			`{"type":"peer_auth","peer_auth":{"data":"!!!!"}}`,
			`{"type":"room_state","members":[{"declaration":{"id":17}}]}`,
			`{"type":"error","code":"stale_generation"}`,
		} {
			if err := ws.WriteMessage(websocket.TextMessage, []byte(raw)); err != nil {
				return
			}
		}
		var reply iceSignalMessage
		if err := ws.ReadJSON(&reply); err != nil {
			received <- err.Error()
			return
		}
		received <- reply.Type
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"), time.Now().Add(time.Second))
	}))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := roomTestCoordinator(t, "a")
	c.auth = newPeerAuthentication(c)
	ctx, cancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer cancel()
	r := c.request()
	err, changed := c.serveSignal(ctx, cancel, conn, DefaultPlatform{}, r, &r)
	if changed || !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("signaling stopped before the server closed it: changed=%v err=%v", changed, err)
	}
	if reply := <-received; reply != "transport_sync" {
		t.Fatalf("valid message after malformed payloads was not handled: %s", reply)
	}
}

func peerAuthTestReady(local, peer *iceCoordinator, decl iceSignalMessage) iceSignalMessage {
	round := 0
	initiator := local.deviceID()
	if peer.deviceID() < initiator {
		initiator = peer.deviceID()
	}
	return iceSignalMessage{SignalMessage: SignalMessage{Type: "transport_ready", PeerDevice: peer.deviceID(), PeerFingerprint: peer.fingerprint},
		RuntimeID: local.runtimeID, PeerRuntimeID: peer.runtimeID, TransportID: "pair", TransportGeneration: 1,
		CoreVersion: CoreVersion, PeerCoreVersion: CoreVersion, WorkerVersion: "1.1.0", PeerDeclaration: decl.Declaration,
		Profile: ProfileICE, SessionVersion: sessionProtocol, InitiatorID: initiator, Phase: "direct",
		RelayPolicy: RelayPolicyUDPTCPTLS, RelayPairing: relayPairingAll, RelayRound: &round,
		RelayOrder: []string{}, PeerRelayOrder: []string{}, RetryAfterMS: 15000}
}

func exchangePeerAuth(t *testing.T, peers []*iceCoordinator, dropACK bool) []iceSignalMessage {
	t.Helper()
	var other []iceSignalMessage
	for step := 0; step < 64; step++ {
		progress := false
		for _, from := range peers {
			select {
			case message := <-from.sink.messages:
				progress = true
				if message.PeerAuth == nil {
					other = append(other, message)
					continue
				}
				if dropACK && message.PeerAuth.Stage == "ack" {
					continue
				}
				for _, to := range peers {
					if to.auth.local == message.PeerAuth.To {
						if err := to.auth.receive(message.PeerAuth); err != nil {
							t.Fatal(err)
						}
					}
				}
			default:
			}
		}
		if !progress {
			return other
		}
	}
	t.Fatal("authentication exchange did not settle")
	return nil
}

func TestPeerPAKEAdmissionAndSignalBinding(t *testing.T) {
	for _, attack := range []string{"none", "password", "fingerprint"} {
		t.Run(attack, func(t *testing.T) {
			a, b := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
			a.sessions, b.sessions = newSessionManager(time.Minute), newSessionManager(time.Minute)
			t.Cleanup(func() {
				for _, c := range []*iceCoordinator{a, b} {
					for _, p := range c.peerList() {
						p.close()
					}
					c.sessions.close()
				}
			})
			a.desired.Config.Consume = []Consume{{ID: "world", Expose: HostPort{"127.0.0.1", 25566}}}
			b.desired.Config.Provide = []Provide{{ID: "world", Service: ServiceEndpoint{"tcp", "127.0.0.1", 25565}, Discovery: "minecraft"}}
			if attack == "password" {
				b.desired.Config.Token = "another-room-password"
			}
			a.auth, b.auth = newPeerAuthentication(a), newPeerAuthentication(b)
			ja, jb := a.memberDeclaration(a.request(), 1), b.memberDeclaration(b.request(), 1)
			wire, _ := json.Marshal(ja)
			if ja.Token != "" || strings.Contains(string(wire), a.request().Config.Token) {
				t.Fatal("room secret leaked into join")
			}
			ma, mb := peerAuthTestReady(a, b, jb), peerAuthTestReady(b, a, ja)
			mapping := peerMappingRecord{Key: "world", ID: "world", Provider: "b", Consumer: "a", Service: b.desired.Config.Provide[0].Service, Expose: a.desired.Config.Consume[0].Expose}
			ma.Mappings, mb.Mappings = []peerMappingRecord{mapping}, []peerMappingRecord{mapping}
			if a.auth.authorize(&ma) || b.auth.authorize(&mb) {
				t.Fatal("connection permitted before key confirmation")
			}
			// Simulate an untrusted signaling service. It can rewrite the advertised
			// identity and route messages, but cannot change either endpoint's key.
			for step := 0; step < 32; step++ {
				progress := false
				for _, pair := range [][2]*iceCoordinator{{a, b}, {b, a}} {
					select {
					case message := <-pair[0].sink.messages:
						if message.PeerAuth == nil {
							continue
						}
						m := *message.PeerAuth
						if attack == "fingerprint" {
							if pair[0] == a {
								m.From.Fingerprint = strings.Repeat("c", 64)
							} else {
								m.To = a.auth.local
							}
						}
						if err := pair[1].auth.receive(&m); err != nil {
							t.Fatal(err)
						}
						progress = true
					default:
					}
				}
				if !progress {
					break
				}
			}
			if attack != "none" {
				if a.auth.authorize(&ma) || b.auth.authorize(&mb) || len(a.peers) != 0 || len(b.peers) != 0 {
					t.Fatal("unauthenticated peer obtained transport admission")
				}
				if attack == "password" {
					left, right := a.auth.pendingFault(time.Now()), b.auth.pendingFault(time.Now())
					if (left == nil || left.Code != "peer_auth_failed") && (right == nil || right.Code != "peer_auth_failed") {
						t.Fatal("password rejection was lost before transport admission", left, right)
					}
				}
				return
			}
			if !a.auth.authorize(&ma) || !b.auth.authorize(&mb) {
				t.Fatal("matching passwords did not authenticate")
			}
			// The ACK handler must create the peer synchronously. If a proof
			// arrives while no peer exists, a later replay must remain usable.
			p := a.peers["pair"]
			if p == nil || b.peers["pair"] == nil {
				t.Fatal("ACK returned before transport admission")
			}
			description := signalMessage("ice_description")
			description.TransportID, description.TransportGeneration, description.ToPeerID = "pair", 1, "a"
			description.Ufrag, description.Pwd = "test-ufrag", strings.Repeat("p", 24)
			sealedDescription, err := b.auth.seal(description)
			if err != nil {
				t.Fatal(err)
			}
			a.mu.Lock()
			delete(a.peers, "pair")
			a.mu.Unlock()
			if err := a.handle(sealedDescription, a.request(), a.platform); err != nil {
				t.Fatal(err)
			}
			a.mu.Lock()
			a.peers["pair"] = p
			a.mu.Unlock()
			if err := a.handle(sealedDescription, a.request(), a.platform); err != nil {
				t.Fatal(err)
			}
			select {
			case received := <-p.pending.events:
				if received.Ufrag != description.Ufrag || received.Pwd != description.Pwd {
					t.Fatal("ICE description changed after ACK")
				}
			default:
				t.Fatal("ICE description was lost or its replay consumed before admission")
			}
			changedMapping := ma
			changedMapping.Mappings = append([]peerMappingRecord(nil), ma.Mappings...)
			changedMapping.Mappings[0].Service.Port++
			if a.auth.authorize(&changedMapping) {
				t.Fatal("Worker changed a signed service endpoint")
			}
			localMapping := mb
			localMapping.Mappings = changedMapping.Mappings
			if b.auth.authorize(&localMapping) {
				t.Fatal("mapping admitted despite a different local service")
			}
			changedMapping = mb
			changedMapping.Mappings = append([]peerMappingRecord(nil), mb.Mappings...)
			changedMapping.Mappings[0].Expose.Port++
			if b.auth.authorize(&changedMapping) {
				t.Fatal("Worker changed a signed consume endpoint")
			}
			localMapping = ma
			localMapping.Mappings = changedMapping.Mappings
			if a.auth.authorize(&localMapping) {
				t.Fatal("mapping admitted despite a different local listener")
			}
			member := voiceRoomMember{DeviceName: "b", RuntimeID: b.runtimeID, CertFingerprint: b.fingerprint, Declaration: jb.DiscoveryDeclaration}
			services, ok := a.auth.memberServices(member)
			if !ok || len(services) != 1 || services[0].ID != "world" {
				t.Fatal("authenticated discovery declaration was lost")
			}
			b.room.mu.Lock()
			b.room.directory["b"] = voiceRoomMember{DeviceName: "b", RuntimeID: b.runtimeID, Declaration: jb.DiscoveryDeclaration}
			b.room.mu.Unlock()
			localServices := b.room.snapshot().Services
			if len(localServices) != 1 || localServices[0].ID != "world" || localServices[0].DeviceName != "b" {
				t.Fatal("local discovery was lost when Worker omitted unsigned services")
			}
			r := b.request()
			r.Config.Provide = nil
			for i := 0; i < 64; i++ {
				r.Config.Provide = append(r.Config.Provide, Provide{ID: fmt.Sprintf("%048d%016d", 0, i), Service: ServiceEndpoint{"tcp", "127.0.0.1", 25565},
					Discovery: "minecraft", Minecraft: MinecraftMetadata{Description: strings.Repeat("世", 64), Version: "1.21", Online: 1, Max: 20}})
			}
			if err := r.Config.Validate(); err != nil {
				t.Fatal(err)
			}
			large := b.memberDeclaration(r, 2)
			declaration, _ := json.Marshal(large.Declaration)
			join, _ := json.Marshal(large)
			if large.Declaration == nil || len(declaration) > peerDeclarationLimit || len(join) > 128*1024 {
				t.Fatal("valid Minecraft configuration overflowed its compact permission declaration")
			}
			body, err := base64.StdEncoding.DecodeString(large.Declaration.Body)
			if err != nil || bytes.Contains(body, []byte("minecraft")) || bytes.Contains(body, []byte("127.0.0.1")) {
				t.Fatal("permission declaration repeated variable-length mapping metadata")
			}
			var signed peerMemberDeclaration
			if json.Unmarshal(body, &signed) != nil || large.TransportEpoch != 2 || signed.TransportEpoch != large.TransportEpoch {
				t.Fatal("signed and advertised network epochs must match the configuration snapshot")
			}
			boundedServices := discoveryServices(r.Config.Provide)
			encodedServices, _ := json.Marshal(boundedServices)
			if len(boundedServices) == 0 || len(boundedServices) >= 64 || len(encodedServices) > 2048 {
				t.Fatal("local discovery did not apply the signed directory byte limit")
			}
			alteredDiscovery := *member.Declaration
			alteredDiscovery.Body = "e30="
			member.Declaration = &alteredDiscovery
			if _, ok := a.auth.memberServices(member); ok {
				t.Fatal("Worker replaced authenticated discovery metadata")
			}
			changed := ma
			changed.PeerFingerprint = strings.Repeat("d", 64)
			if a.auth.authorize(&changed) {
				t.Fatal("Worker replaced an authenticated fingerprint")
			}
			forged := *ma.PeerDeclaration
			forged.Body = "e30="
			changed = ma
			changed.PeerDeclaration = &forged
			if a.auth.authorize(&changed) {
				t.Fatal("Worker replaced a signed declaration")
			}
			// Invalid reauthentication must leave the live session key intact.
			b.auth.receive(&peerAuthMessage{From: a.auth.local, To: b.auth.local, Session: strings.Repeat("e", 32), Stage: "hello"})
			signal := signalMessage("ice_candidate")
			signal.TransportID, signal.TransportGeneration, signal.ToPeerID = "pair", 1, "b"
			signal.ICECandidate = "candidate:1 1 udp 1 127.0.0.1 34567 typ host"
			sealed, err := a.auth.seal(signal)
			if err != nil {
				t.Fatal(err)
			}
			bad := sealed
			proof := *sealed.PeerProof
			bad.PeerProof = &proof
			proof.Body = append([]byte(nil), proof.Body...)
			proof.Body[0] ^= 1
			if _, ok := b.auth.open(bad); ok {
				t.Fatal("altered candidate passed authentication")
			}
			// Outer Worker fields cannot override the authenticated inner message.
			sealed.ICECandidate = "candidate:1 1 udp 1 192.0.2.1 80 typ host"
			opened, ok := b.auth.open(sealed)
			if !ok || opened.ICECandidate != signal.ICECandidate {
				t.Fatal("trusted Worker candidate instead of authenticated candidate")
			}
			if _, ok = b.auth.open(sealed); ok {
				t.Fatal("replayed candidate accepted")
			}
			timing := signalMessage("nat_punch")
			timing.TransportID, timing.TransportGeneration = "pair", 1
			timing.Punch = &natPunchSignal{Kind: "go", Nonce: strings.Repeat("a", 64), Round: 1, Trial: 1,
				Plan: &natPunchPlan{IP: "192.0.2.1", Port: 80}}
			opened, ok = b.auth.open(timing)
			if !ok || opened.Punch.Plan != nil || opened.Punch.Nonce != timing.Punch.Nonce {
				t.Fatal("Worker timing hint carried an unauthenticated target")
			}
			timing.Punch.DelayMS = natPunchMaxSignalRTT.Milliseconds()
			if _, ok = b.auth.open(timing); ok {
				t.Fatal("unbounded Worker timing hint accepted")
			}
			old := signalMessage("joined")
			old.SignalVersion = 2
			if a.handle(old, a.request(), a.platform) == nil {
				t.Fatal("silently downgraded to legacy authentication")
			}
		})
	}
}

func TestPendingAuthenticationFaultLifetime(t *testing.T) {
	c, peer := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	c.auth, peer.auth = newPeerAuthentication(c), newPeerAuthentication(peer)
	m := peerAuthTestReady(c, peer, peer.memberDeclaration(peer.request(), 1))
	m.RoomControl = true
	if c.auth.authorize(&m) || c.auth.pendingFault(time.Now()) != nil {
		t.Fatal("pending authentication was admitted or reported as failed immediately")
	}
	if views := c.snapshot(); len(views) != 1 || views[0].PeerID != "b" || views[0].State != "authenticating" ||
		views[0].TransportID != m.TransportID || views[0].Generation != m.TransportGeneration || views[0].Error != nil || len(c.peers) != 0 {
		t.Fatal("queued connection did not expose authentication progress without opening a transport", views)
	}
	fault := c.auth.pendingFault(time.Now().Add(peerAuthTimeout))
	if fault == nil || fault.Code != "peer_auth_timeout" || !strings.Contains(fault.Message, "设备 b") {
		t.Fatal("timed out admission was invisible", fault)
	}
	state := c.auth.states[peer.auth.local]
	state.failure = &Fault{Code: "peer_auth_failed", Message: "fixture failure"}
	r := c.request()
	e := NewEngine(Options{})
	e.request, e.run = &r, &engineRun{ctx: c.ctx, ice: c}
	e.requested, e.state, e.signal = true, "running", "joined"
	t.Cleanup(func() { e.run = nil; _ = e.Close() })
	if snapshot := e.Snapshot(); snapshot.Error == nil || snapshot.Error.Code != "peer_auth_failed" || snapshot.EngineState != "running" || snapshot.SignalState != "joined" ||
		len(snapshot.PeerTransports) != 1 || snapshot.PeerTransports[0].State != "error" || snapshot.PeerTransports[0].Error == nil {
		t.Fatal("pre-transport fault was lost or changed connection state", snapshot)
	}
	e.lastError = &Fault{Code: "signal_auth_failed", Message: "signal failed"}
	if e.Snapshot().Error.Code != "signal_auth_failed" {
		t.Fatal("pending peer failure hid the signaling failure")
	}
	e.lastError = nil
	fault = c.auth.pendingFault(time.Now())
	fault.Message = "caller mutation"
	if state.failure.Message != "fixture failure" {
		t.Fatal("snapshot exposed a mutable authentication failure")
	}
	state.confirmed = true
	if c.auth.pendingFault(time.Now()) != nil {
		t.Fatal("confirmed authentication retained an old failure")
	}
	if e.Snapshot().Error != nil {
		t.Fatal("engine snapshot retained a resolved authentication failure")
	}
	state.confirmed = false
	c.auth.pendingAt[authTransportKey(m)] = time.Now().Add(-peerAuthTimeout)
	state.failure = nil
	var notices []Event
	c.emit = func(event Event) { notices = append(notices, event) }
	c.auth.retry(time.Now())
	c.auth.retry(time.Now())
	if len(notices) != 1 || notices[0].Error == nil || notices[0].Error.Code != "peer_auth_timeout" {
		t.Fatal("timeout did not notify snapshot-only hosts once", notices)
	}
	c.auth.forgetTransport(m.TransportID)
	c.auth.retry(time.Now())
	if len(notices) != 2 || notices[1].Error != nil {
		t.Fatal("clearing a pending fault did not refresh hosts", notices)
	}
	if c.auth.pendingFault(time.Now().Add(peerAuthTimeout)) != nil {
		t.Fatal("revoked transport retained an authentication failure")
	}
	if len(c.snapshot()) != 0 {
		t.Fatal("revoked request retained an authentication progress entry")
	}
}

func TestPeerPAKEReauthenticationRecovery(t *testing.T) {
	a, b := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	a.desired.Config.Voice.Enabled, b.desired.Config.Voice.Enabled = true, true
	a.auth, b.auth = newPeerAuthentication(a), newPeerAuthentication(b)
	t.Cleanup(func() {
		for _, c := range []*iceCoordinator{a, b} {
			for _, p := range c.peerList() {
				p.close()
			}
		}
	})
	ja, jb := a.memberDeclaration(a.request(), 1), b.memberDeclaration(b.request(), 1)
	ma, mb := peerAuthTestReady(a, b, jb), peerAuthTestReady(b, a, ja)
	ma.Voice, mb.Voice = true, true
	a.auth.authorize(&ma)
	b.auth.authorize(&mb)
	exchangePeerAuth(t, []*iceCoordinator{a, b}, true)
	old := b.auth.bindings[authTransportKey(mb)]
	if old == nil || !old.confirmed || a.auth.states[b.auth.local].confirmed {
		t.Fatal("fixture did not lose the final ACK")
	}
	oldAttempt := b.peers["pair"].pending
	oldSignal := signalMessage("ice_candidate")
	oldSignal.TransportID, oldSignal.TransportGeneration, oldSignal.ToPeerID = "pair", 1, "a"
	oldSignal.ICECandidate = "candidate:1 1 udp 1 127.0.0.1 30000 typ host"
	oldProof, err := b.auth.seal(oldSignal)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a.auth.states[b.auth.local].created = now.Add(-peerAuthTimeout - time.Second)
	a.auth.retry(now)
	if _, exists := a.auth.pending[authTransportKey(ma)]; !exists {
		t.Fatal("timeout discarded the connection intent")
	}
	select {
	case ready := <-a.room.notices:
		if err := a.handle(ready, a.request(), a.platform); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("timeout did not schedule another authentication attempt")
	}
	if state := a.auth.states[b.auth.local]; state == nil || state.session == old.session {
		t.Fatal("retry was held beyond the authentication timeout")
	}
	exchangePeerAuth(t, []*iceCoordinator{a, b}, false)
	// Worker transport_sync replays the still-current generation on each side.
	if err := b.handle(mb, b.request(), b.platform); err != nil {
		t.Fatal(err)
	}
	left, right := a.auth.bindings[authTransportKey(ma)], b.auth.bindings[authTransportKey(mb)]
	if left == nil || right == old || left.session != right.session || !bytes.Equal(left.key, right.key) {
		t.Fatal("reauthenticated transport kept an old session binding")
	}
	if oldAttempt.ctx.Err() == nil {
		t.Fatal("old ICE attempt survived reauthentication")
	}
	freshGeneration := false
	for _, message := range exchangePeerAuth(t, []*iceCoordinator{a, b}, false) {
		if message.Type == "transport_restart" && message.Reason == "peer_auth_changed" && message.ExpectedGeneration == 1 {
			freshGeneration = true
		}
	}
	if !freshGeneration {
		t.Fatal("reauthentication reused cached ICE and Hole authorization")
	}
	ma.TransportGeneration, mb.TransportGeneration = 2, 2
	for _, pair := range []struct {
		c *iceCoordinator
		m iceSignalMessage
	}{{a, ma}, {b, mb}} {
		if err := pair.c.handle(pair.m, pair.c.request(), pair.c.platform); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := a.auth.open(oldProof); ok {
		t.Fatal("old cached proof survived reauthentication")
	}
	signal := oldSignal
	signal.TransportGeneration, signal.ToPeerID = 2, "b"
	proof, err := a.auth.seal(signal)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.handle(proof, b.request(), b.platform); err != nil {
		t.Fatal(err)
	}
	select {
	case received := <-b.peers["pair"].pending.events:
		if received.ICECandidate != signal.ICECandidate {
			t.Fatal("fresh ICE candidate changed")
		}
	default:
		t.Fatal("fresh ICE proof was rejected after reauthentication")
	}
	stale := ma
	stale.TransportID = "expired"
	key := authTransportKey(stale)
	a.auth.pending[key], a.auth.pendingAt[key] = stale, now.Add(-2*time.Minute-time.Second)
	a.auth.retry(now)
	resync := false
	for _, message := range exchangePeerAuth(t, []*iceCoordinator{a, b}, false) {
		resync = resync || message.Type == "transport_sync"
	}
	if !resync {
		t.Fatal("expired connection intent did not request a fresh transport sync")
	}

	// Only the responder loses its cache. The initiator must keep the old
	// binding usable until it receives confirmation of the replacement.
	delete(b.auth.states, a.auth.local)
	if b.auth.authorize(&mb) {
		t.Fatal("responder admitted transport after losing its session")
	}
	var request iceSignalMessage
	select {
	case request = <-b.sink.messages:
	default:
		t.Fatal("missing responder reauthentication request")
	}
	if request.PeerAuth == nil || request.PeerAuth.Stage != "request" {
		t.Fatal("expected responder reauthentication request")
	}
	if err := a.auth.receive(request.PeerAuth); err != nil {
		t.Fatal(err)
	}
	if !a.auth.authorize(&ma) || ma.authState != left {
		t.Fatal("unconfirmed replacement displaced the active binding")
	}
	exchangePeerAuth(t, []*iceCoordinator{a, b}, false)
	if !a.auth.authorize(&ma) || !b.auth.authorize(&mb) || ma.authState == left || ma.authState.session != mb.authState.session {
		t.Fatal("responder-initiated recovery did not establish a shared replacement")
	}
}

func TestPeerPAKEParallelRelayLateAdmission(t *testing.T) {
	a, b, relay := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b"), roomTestCoordinator(t, "c")
	a.desired.Config.Relay.Device, b.desired.Config.Relay.Device = "c", "c"
	a.desired.Config.Relay.Order, b.desired.Config.Relay.Order = []string{"hole"}, []string{"hole"}
	a.desired.Config.Consume = []Consume{{ID: "world", Expose: HostPort{"127.0.0.1", 25566}}}
	b.desired.Config.Provide = []Provide{{ID: "world", Service: ServiceEndpoint{"tcp", "127.0.0.1", 25565}}}
	relay.desired.Config.Transport.FixedEndpoint = &FixedEndpointConfig{Listen: "127.0.0.1:39001", Advertise: "127.0.0.1:39001"}
	relay.desired.Config.Relay.Serve.Enabled = true
	for _, c := range []*iceCoordinator{a, b, relay} {
		c.auth = newPeerAuthentication(c)
		c.sessions = newSessionManager(time.Minute)
	}
	t.Cleanup(func() {
		for _, c := range []*iceCoordinator{a, b, relay} {
			c.cancel()
			for _, p := range c.peerList() {
				p.close()
			}
			c.sessions.close()
		}
	})
	jb, jr := b.memberDeclaration(b.request(), 1), relay.memberDeclaration(relay.request(), 1)
	a.auth.states[b.auth.local] = &peerAuthState{peer: b.auth.local, confirmed: true, key: bytes.Repeat([]byte{1}, 32),
		session: strings.Repeat("b", 32), created: time.Now(), seen: map[uint64]bool{}}
	// Isolate admission from CPace math: only the relay's final ACK is pending.
	waitingRelay := &peerAuthState{peer: relay.auth.local, key: bytes.Repeat([]byte{2}, 32),
		session: strings.Repeat("c", 32), created: time.Now(), seen: map[uint64]bool{}}
	a.auth.states[relay.auth.local] = waitingRelay
	main := peerAuthTestReady(a, b, jb)
	main.TransportGeneration = 2
	main.HoleVersion, main.HoleDevice, main.PeerHoleDevice = HoleRelayVersion, "c", "c"
	main.RelayOrder, main.PeerRelayOrder = []string{"hole"}, []string{"hole"}
	main.RelayPlan = deviceRelayPlan(main.RelayOrder, main.PeerRelayOrder, "c", "c")
	main.PathUpgrade, main.ParallelStart, main.UpgradeProbe = true, true, true
	main.LiveConfig, main.VoiceRevision = true, 1
	main.Mappings = []peerMappingRecord{{Key: "world", ID: "world", Provider: "b", Consumer: "a",
		Service: b.desired.Config.Provide[0].Service, Expose: a.desired.Config.Consume[0].Expose}}
	// The retained relay can retry beyond the direct candidate's generation.
	child := main
	child.TransportGeneration, child.Phase, child.UpgradeProbe = 3, "hole", false
	round := 1
	child.RelayRound, child.RelayDeclaration = &round, jr.Declaration
	child.Hole = &holeGrant{AuthMode: peerAuthMode, LocalManagement: true,
		Device: "c", Endpoint: jr.FixedEndpoint, RelayRuntime: relay.runtimeID, RelayEpoch: 1,
		Route: strings.Repeat("d", 32), Generation: 3,
		Devices: [2]string{"a", "b"}, Runtimes: [2]string{a.runtimeID, b.runtimeID}, Epochs: [2]string{"1", "1"}}
	main.ParallelRelay = &child
	if err := a.handle(main, a.request(), a.platform); err != nil {
		t.Fatal(err)
	}
	parent := a.peers["pair"]
	if parent == nil || parent.relayPeer() == nil {
		t.Fatal("startup branches were not retained while awaiting relay authentication")
	}
	parent.mu.Lock()
	directAttempt := parent.pending
	parent.mu.Unlock()
	if directAttempt == nil {
		t.Fatal("direct candidate did not start before relay authentication")
	}
	// A retry queued before the ACK may be processed after synchronous admission.
	a.auth.retry(time.Now())
	var queued iceSignalMessage
	select {
	case queued = <-a.room.notices:
		if queued.Type != "transport_ready" || queued.TransportGeneration != 3 {
			t.Fatal("retry did not retain the relay notification")
		}
	default:
		t.Fatal("authentication retry did not queue pending admission")
	}
	ack := &peerAuthMessage{From: relay.auth.local, To: a.auth.local, Session: waitingRelay.session, Stage: "ack",
		Data: authMAC(waitingRelay.key, "ack", []byte(waitingRelay.session))}
	if err := a.auth.receive(ack); err != nil {
		t.Fatal(err)
	}
	for _, message := range []iceSignalMessage{queued, main} {
		if err := a.handle(message, a.request(), a.platform); err != nil {
			t.Fatal(err)
		}
	}
	parent.mu.Lock()
	generation, pending, parallel := parent.ready.TransportGeneration, parent.pending, parent.parallelRelay
	parent.mu.Unlock()
	if generation != 2 || pending != directAttempt || directAttempt.ctx.Err() != nil || parallel == nil {
		t.Fatal("late relay admission replaced or cancelled the direct candidate")
	}
	parallel.mu.Lock()
	relayGeneration, relayAttempt := parallel.ready.TransportGeneration, parallel.pending
	parallel.mu.Unlock()
	if relayGeneration != 3 || relayAttempt == nil || relayAttempt.ctx.Err() != nil {
		t.Fatal("authenticated relay did not start on its independent generation")
	}
}

func TestPeerPAKEReauthenticationPreservesDeclarations(t *testing.T) {
	a, b := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	b.desired.Config.Provide = []Provide{{ID: "world", Service: ServiceEndpoint{"tcp", "127.0.0.1", 25565}, Discovery: "minecraft"}}
	a.auth, b.auth = newPeerAuthentication(a), newPeerAuthentication(b)
	oldA, oldB := a.memberDeclaration(a.request(), 1), b.memberDeclaration(b.request(), 1)
	a.auth.startLocked(b.auth.local)
	exchangePeerAuth(t, []*iceCoordinator{a, b}, false)
	// Both permission and discovery revocations precede a successful key rotation.
	b.desired.Config.Provide = nil
	newA, newB := a.memberDeclaration(a.request(), 1), b.memberDeclaration(b.request(), 1)
	for _, pair := range []struct {
		local, peer *iceCoordinator
		old, latest iceSignalMessage
	}{{a, b, oldB, newB}, {b, a, oldA, newA}} {
		s := pair.local.auth.states[pair.peer.auth.local]
		if !pair.local.auth.declarationLocked(s, pair.old.Declaration) || !pair.local.auth.declarationLocked(s, pair.latest.Declaration) {
			t.Fatal("fixture did not accept advancing member revisions")
		}
		member := voiceRoomMember{DeviceName: pair.peer.deviceID(), RuntimeID: pair.peer.runtimeID, CertFingerprint: pair.peer.fingerprint, Declaration: pair.latest.DiscoveryDeclaration}
		if _, ok := pair.local.auth.memberServices(member); !ok {
			t.Fatal("fixture did not accept the latest discovery revision")
		}
	}
	previous := a.auth.states[b.auth.local]
	a.auth.beginLocked(b.auth.local)
	exchangePeerAuth(t, []*iceCoordinator{a, b}, false)
	if a.auth.states[b.auth.local] == previous {
		t.Fatal("fixture did not rotate the PAKE session")
	}
	for _, pair := range []struct {
		local, peer *iceCoordinator
		old, latest iceSignalMessage
	}{{a, b, oldB, newB}, {b, a, oldA, newA}} {
		s := pair.local.auth.states[pair.peer.auth.local]
		if pair.local.auth.declarationLocked(s, pair.old.Declaration) || !pair.local.auth.declarationLocked(s, pair.latest.Declaration) {
			t.Fatal("reauthentication reset the member revision")
		}
		member := voiceRoomMember{DeviceName: pair.peer.deviceID(), RuntimeID: pair.peer.runtimeID, CertFingerprint: pair.peer.fingerprint, Declaration: pair.old.DiscoveryDeclaration}
		if _, ok := pair.local.auth.memberServices(member); ok {
			t.Fatal("reauthentication restored revoked discovery services")
		}
		member.Declaration = pair.latest.DiscoveryDeclaration
		if _, ok := pair.local.auth.memberServices(member); !ok {
			t.Fatal("reauthentication lost the current discovery declaration")
		}
	}
}

func TestPeerPAKETransportRevokeDuringAuthentication(t *testing.T) {
	a, b := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	a.desired.Config.Voice.Enabled = true
	a.auth, b.auth = newPeerAuthentication(a), newPeerAuthentication(b)
	ready := peerAuthTestReady(a, b, b.memberDeclaration(b.request(), 1))
	ready.Voice = true
	if a.auth.authorize(&ready) {
		t.Fatal("transport admitted without PAKE confirmation")
	}
	a.auth.retry(time.Now())
	var queued iceSignalMessage
	select {
	case queued = <-a.room.notices:
	default:
		t.Fatal("missing queued authentication retry")
	}
	revoke := signalMessage("peer_state")
	revoke.TransportID, revoke.PeerDevice, revoke.Reason = ready.TransportID, "b", "revoked"
	if err := a.handle(revoke, a.request(), a.platform); err != nil {
		t.Fatal(err)
	}
	if err := a.handle(queued, a.request(), a.platform); err != nil {
		t.Fatal(err)
	}
	if len(a.auth.pending) != 0 || len(a.peers) != 0 {
		t.Fatal("queued retry restored a revoked transport")
	}
}

func TestPeerPAKETopologyWaitsForAuthentication(t *testing.T) {
	a, b, c := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b"), roomTestCoordinator(t, "c")
	c.auth = newPeerAuthentication(c)
	for _, peer := range []*iceCoordinator{a, b, c} {
		c.room.directory[peer.deviceID()] = voiceRoomMember{DeviceName: peer.deviceID(), RuntimeID: peer.runtimeID, CoreVersion: CoreVersion,
			CertFingerprint: peer.fingerprint, Certificate: peer.room.certificate, TransportEpoch: 1}
	}
	bID, aID := peerAuthIdentity{"b", b.runtimeID, b.fingerprint}, peerAuthIdentity{"a", a.runtimeID, a.fingerprint}
	c.auth.states[bID] = &peerAuthState{peer: bID, confirmed: true, created: time.Now()}
	waiting := &peerAuthState{peer: aID, session: strings.Repeat("d", 32), key: bytes.Repeat([]byte{1}, 32), created: time.Now()}
	c.auth.states[aID] = waiting
	bridge := &roomTestPeer{link: roomLink{PeerID: "b", RuntimeID: b.runtimeID, TransportID: "bc", Generation: 1}}
	c.room.attach(bridge)
	makeNode := func(owner *iceCoordinator, revision uint64, links ...roomLink) roomFrame {
		t.Helper()
		frame, err := owner.room.makeFrame("node", roomNode{DeviceName: owner.deviceID(), RuntimeID: owner.runtimeID, CoreVersion: CoreVersion,
			WorkerVersion: "1.1.0", Epoch: 1, Revision: revision, SignalOnline: true, Resident: true, Neighbours: links}, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return frame
	}
	c.room.accept(makeNode(b, 1, roomLink{"a", a.runtimeID, "ab", 1}, roomLink{"c", c.runtimeID, "bc", 1}), bridge)
	latest := makeNode(a, 2, roomLink{"b", b.runtimeID, "ab", 1})
	c.room.accept(latest, bridge)
	c.room.accept(makeNode(a, 1), bridge)
	if _, exists := c.room.nodes["a"]; exists || c.room.seen[latest.ID] {
		t.Fatal("topology became trusted before authentication")
	}
	if pending := c.room.pendingNodes["a"]; pending.frame.ID != latest.ID {
		t.Fatal("older topology replaced the pending latest revision")
	}
	if err := c.auth.receive(&peerAuthMessage{From: aID, To: c.auth.local, Session: waiting.session, Stage: "ack",
		Data: authMAC(waiting.key, "ack", []byte(waiting.session))}); err != nil {
		t.Fatal(err)
	}
	if c.room.nodes["a"].frame.ID != latest.ID || len(c.room.pendingNodes) != 0 || len(c.room.snapshot().Members) != 3 || !c.room.hasSignalVia() {
		t.Fatal("confirmation did not restore the stable multihop topology")
	}
}

func TestPeerPAKENATPunchKeyBinding(t *testing.T) {
	a, b := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	a.auth, b.auth = newPeerAuthentication(a), newPeerAuthentication(b)
	ma, mb := peerAuthTestReady(a, b, iceSignalMessage{}), peerAuthTestReady(b, a, iceSignalMessage{})
	for _, pair := range []struct {
		local, peer *iceCoordinator
		ready       *iceSignalMessage
	}{{a, b, &ma}, {b, a, &mb}} {
		s := &peerAuthState{peer: pair.peer.auth.local, session: strings.Repeat("c", 32), key: bytes.Repeat([]byte{1}, 32), confirmed: true}
		pair.ready.authState = s
		pair.local.auth.bindings[authTransportKey(*pair.ready)] = s
	}
	first, second := strings.Repeat("a", 64), strings.Repeat("b", 64)
	key, err := a.auth.punchKey(ma, first, second)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := b.auth.punchKey(mb, second, first)
	if err != nil || !bytes.Equal(key, remote) {
		t.Fatal("endpoints derived different punch keys", err)
	}
	packet := natPunchPacket{kind: 1, round: 1, sequence: 1}
	visible := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%d/%s/%s", natPunchVersion, ma.TransportID, ma.TransportGeneration, first, second)))
	if _, ok := decodeNATPunch(packet.encode(visible[:]), key, 1); ok {
		t.Fatal("Worker-visible nonces authorized a UDP packet")
	}
	if _, ok := decodeNATPunch(packet.encode(key), remote, 1); !ok {
		t.Fatal("authenticated peer UDP packet was rejected")
	}
	ma.TransportGeneration++
	a.auth.bindings[authTransportKey(ma)] = ma.authState
	other, err := a.auth.punchKey(ma, first, second)
	if err != nil || bytes.Equal(key, other) {
		t.Fatal("punch key was not bound to the transport generation", err)
	}
	ma.authState = nil
	if _, err := a.auth.punchKey(ma, first, second); err == nil {
		t.Fatal("punch key available without the admitted PAKE session")
	}
}

func TestPeerPAKEDiscoveryDoesNotBlockRoomUpdates(t *testing.T) {
	a, b := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	a.desired.Config.Provide = []Provide{{ID: "local", Service: ServiceEndpoint{"tcp", "127.0.0.1", 25565}, Discovery: "minecraft"}}
	a.auth = newPeerAuthentication(a)
	peer := peerAuthIdentity{"b", b.runtimeID, b.fingerprint}
	a.auth.states[peer] = &peerAuthState{peer: peer, confirmed: true, created: time.Now()}
	declaration, err := b.room.makeFrame("discovery", peerDiscoveryDeclaration{Revision: 1,
		Services: []ServiceAdvertisement{{ID: "remote", Protocol: "tcp", Kind: "minecraft"}}}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	a.room.directory["b"] = voiceRoomMember{DeviceName: "b", RuntimeID: b.runtimeID, CertFingerprint: b.fingerprint, Declaration: &declaration}
	a.room.directory["c"] = voiceRoomMember{DeviceName: "c", RuntimeID: strings.Repeat("c", 32), CertFingerprint: strings.Repeat("d", 64),
		Services: []ServiceAdvertisement{{ID: "unsigned", Protocol: "tcp", Kind: "minecraft"}}}
	// A passive discovery snapshot must finish even while signaling is blocked.
	a.mu.Lock()
	ownerLocked := true
	snapshotDone := make(chan struct{})
	var updated chan struct{}
	var snapshot RoomSnapshot
	defer func() {
		if ownerLocked {
			a.mu.Unlock()
		}
		<-snapshotDone
		if updated != nil {
			<-updated
		}
	}()
	go func() {
		snapshot = a.room.snapshot()
		close(snapshotDone)
	}()
	select {
	case <-snapshotDone:
	case <-time.After(time.Second):
		t.Fatal("passive discovery tried to acquire the signaling lock")
	}
	updated = make(chan struct{})
	go func() {
		a.room.bindPeer("b", b.runtimeID, b.fingerprint, CoreVersion, DevicePlatformCLI)
		close(updated)
	}()
	select {
	case <-updated:
	case <-time.After(time.Second):
		t.Fatal("passive discovery blocked the room update")
	}
	a.mu.Unlock()
	ownerLocked = false
	if len(a.auth.states) != 1 || len(a.sink.messages) != 0 {
		t.Fatal("snapshot authenticated an unknown directory member")
	}
	if len(snapshot.Services) != 2 || snapshot.Services[0].DeviceName != "a" || snapshot.Services[0].ID != "local" ||
		snapshot.Services[1].DeviceName != "b" || snapshot.Services[1].ID != "remote" {
		t.Fatal("snapshot lost authenticated/local discovery or exposed unsigned metadata", snapshot.Services)
	}
}

func TestPeerAuthCacheAdmission(t *testing.T) {
	c, a := roomTestCoordinator(t, "c"), roomTestCoordinator(t, "a")
	c.auth, a.auth = newPeerAuthentication(c), newPeerAuthentication(a)
	now := time.Now()
	var active, relay *peerAuthState
	for i := 0; i < peerAuthLimit; i++ {
		peer := peerAuthIdentity{fmt.Sprintf("old-%02d", i), fmt.Sprintf("%032x", i+1), strings.Repeat("f", 64)}
		s := &peerAuthState{peer: peer, confirmed: true, created: now.Add(-time.Duration(i) * time.Second)}
		c.auth.states[peer] = s
		if i == 31 {
			active = s
			c.auth.bindings["active/1"] = s
		} else if i == 30 {
			relay = s
			c.auth.grants["relay/1"] = peerRelayAuthBinding{states: [2]*peerAuthState{s}}
		}
	}
	fresh := peerAuthIdentity{"old-00", strings.Repeat("d", 32), strings.Repeat("e", 64)}
	if c.auth.startLocked(fresh) == nil || len(c.auth.states) != peerAuthLimit {
		t.Fatal("historical runtimes exhausted initiator admission")
	}
	session := strings.Repeat("a", 32)
	_, hello, err := cpace.NewInitiator(a.auth.config(c.auth.local, session))
	if err != nil {
		t.Fatal(err)
	}
	if err := c.auth.receive(&peerAuthMessage{From: a.auth.local, To: c.auth.local, Session: session, Stage: "hello", Data: hello}); err != nil {
		t.Fatal(err)
	}
	if s := c.auth.states[a.auth.local]; s == nil || s.responder == nil || len(c.auth.states) != peerAuthLimit {
		t.Fatal("historical runtimes exhausted responder admission")
	}
	if c.auth.states[active.peer] != active || c.auth.states[relay.peer] != relay {
		t.Fatal("admission evicted an active connection or relay authorization")
	}
	for id, s := range c.auth.states {
		c.auth.bindings[id.Runtime+"/1"] = s
	}
	if c.auth.startLocked(peerAuthIdentity{"new-device", strings.Repeat("e", 32), strings.Repeat("e", 64)}) != nil {
		t.Fatal("admission evicted an in-use authentication state")
	}
}

func TestHolePAKERouteAuthorization(t *testing.T) {
	a, b, relay := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b"), roomTestCoordinator(t, "c")
	a.desired.Config.Voice.Enabled, b.desired.Config.Voice.Enabled = true, true
	a.desired.Config.Relay.Device, b.desired.Config.Relay.Device = "c", "c"
	relay.desired.Config.Transport.FixedEndpoint = &FixedEndpointConfig{Listen: "127.0.0.1:39001", Advertise: "127.0.0.1:39001"}
	relay.desired.Config.Relay.Serve.Enabled = true
	peers := []*iceCoordinator{a, b, relay}
	for _, c := range peers {
		c.auth = newPeerAuthentication(c)
	}
	// Authentication itself is covered above; install matching confirmed PAKE
	// sessions here so this case isolates three-party route authorization.
	for i, left := range peers {
		for j, right := range peers {
			if i == j {
				continue
			}
			keyByte := byte(i + j + 1)
			left.auth.states[right.auth.local] = &peerAuthState{peer: right.auth.local, confirmed: true, session: fmt.Sprintf("%032x", i+j+1),
				key: bytes.Repeat([]byte{keyByte}, 32), created: time.Now(), seen: map[uint64]bool{}}
		}
	}
	ja, jb, jr := a.memberDeclaration(a.request(), 1), b.memberDeclaration(b.request(), 1), relay.memberDeclaration(relay.request(), 1)
	g := *testHoleGrant()
	g.Keys, g.AuthMode = [2]string{}, peerAuthMode
	g.Device, g.Endpoint, g.RelayRuntime, g.RelayEpoch = "c", jr.FixedEndpoint, relay.runtimeID, 1
	g.Devices, g.Runtimes, g.Epochs = [2]string{"a", "b"}, [2]string{a.runtimeID, b.runtimeID}, [2]string{"1", "1"}
	g.LocalManagement = true
	ma, mb := peerAuthTestReady(a, b, jb), peerAuthTestReady(b, a, ja)
	for _, m := range []*iceSignalMessage{&ma, &mb} {
		m.Voice = true
		m.Hole, m.RelayDeclaration = &g, jr.Declaration
		m.HoleDevice, m.PeerHoleDevice = "c", "c"
		m.Phase = "hole"
	}
	mr := iceSignalMessage{SignalMessage: SignalMessage{Type: "hole_grant"}, TransportID: "pair", TransportGeneration: 1,
		WorkerVersion: "1.1.0", Hole: &g, MemberDeclarations: []roomFrame{*ja.Declaration, *jb.Declaration}}
	if !a.auth.authorize(&ma) || !b.auth.authorize(&mb) || !relay.auth.authorizeRelayGrant(&mr) {
		t.Fatal("authenticated endpoints did not authorize their selected Hole relay")
	}
	if ma.Hole.localKeys[0] != mr.Hole.localKeys[0] || mb.Hole.localKeys[1] != mr.Hole.localKeys[1] || ma.Hole.localKeys[1] != ([32]byte{}) || mb.Hole.localKeys[0] != ([32]byte{}) || mr.Hole.localKeys[0] == mr.Hole.localKeys[1] {
		t.Fatal("Hole keys were not separated into endpoint-to-relay sessions")
	}
	wire, _ := json.Marshal(mr)
	var public iceSignalMessage
	if json.Unmarshal(wire, &public) != nil {
		t.Fatal("grant did not serialize")
	}
	if _, err := newHoleAuth(public.Hole); err == nil {
		t.Fatal("Worker-visible grant contained usable registration keys")
	}
	relayAuth, err := newHoleAuth(mr.Hole)
	if err != nil {
		t.Fatal(err)
	}
	leftAuth, _ := newHoleAuth(ma.Hole)
	rightAuth, _ := newHoleAuth(mb.Hole)
	f, route, attacker := routeOnlyFixture(t)
	route.auth, route.grant = relayAuth, *mr.Hole
	route.id, route.generation, route.activity = "pair", 1, [2]time.Time{time.Now(), time.Now()}
	f.grants = map[string]holeGrantMark{"pair": {generation: 1, local: true}}
	forged := &holeFrame{n: holeHeader, address: route.address[0]}
	attacker.sign(forged.data[:forged.n], holeRegister, 0, 1)
	if f.route(forged) || route.pending[0].IsValid() {
		t.Fatal("Worker could register an address using its own route keys")
	}
	packet := &holeFrame{n: holeHeader + 4, address: route.address[0]}
	copy(packet.data[holeHeader:], "QUIC")
	leftAuth.sign(packet.data[:packet.n], holeData, 0, 1)
	if rightAuth.validFor(packet.data[:packet.n], 1) || !f.route(packet) || !rightAuth.validFor(packet.data[:packet.n], 1) || packet.data[5] != 0 || binarySequence(packet.data[:packet.n]) != 1 || string(packet.data[holeHeader:packet.n]) != "QUIC" {
		t.Fatal("forwarder did not authenticate and re-sign the original QUIC packet")
	}
	changed := mr
	changedGrant := *mr.Hole
	changedGrant.localKeys[0][0] ^= 1
	changed.Hole = &changedGrant
	if err := f.install(changed); err == nil {
		t.Fatal("changed authentication keys revived an existing Hole route")
	}
	changed = ma
	changedGrant = *ma.Hole
	changedGrant.localKeys[0][0] ^= 1
	changed.Hole = &changedGrant
	p := &icePeer{coordinator: a, ctx: a.ctx, ready: ma, online: true}
	if !p.restartAuthentication(changed) {
		t.Fatal("Hole reauthentication did not request a fresh transport generation")
	}
}

func TestPeerRelayRevokeDuringAuthentication(t *testing.T) {
	c := roomTestCoordinator(t, "c")
	c.auth = newPeerAuthentication(c)
	grant := iceSignalMessage{SignalMessage: SignalMessage{Type: "peer_relay_grant"}, TransportID: "pair", TransportGeneration: 2,
		PeerRelay: &peerRelayGrant{Route: strings.Repeat("a", 32), TransportID: "pair", Generation: 2, LocalManagement: true}}
	if err := c.handlePeerRelayGrant(grant); err != nil {
		t.Fatal(err)
	}
	key := grant.Type + ":" + authTransportKey(grant)
	queued, ok := c.auth.pending[key]
	if !ok {
		t.Fatal("expected a pending grant")
	}
	revoke := signalMessage("peer_relay_revoke")
	revoke.PeerRelay = grant.PeerRelay
	if err := c.handlePeerRelayGrant(revoke); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.auth.pending[key]; ok {
		t.Fatal("revoke left the grant pending")
	}
	if err := c.handlePeerRelayGrant(queued); err != nil || len(c.auth.pending) != 0 {
		t.Fatal("queued retry restored the revoked grant", err)
	}
}
