package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type pairCacheTestPlatform struct {
	DefaultPlatform
	seed byte
}

func (p pairCacheTestPlatform) NATCacheKey(scope string) ([]byte, error) {
	key := sha256.Sum256(append([]byte{p.seed}, []byte(scope)...))
	return key[:], nil
}

func (p pairCacheTestPlatform) InterfaceSnapshots(context.Context) ([]InterfaceSnapshot, error) {
	return []InterfaceSnapshot{{Name: "wan", Up: true, Addresses: []string{"192.0.2.1"}}}, nil
}

func sealPairForTest(t *testing.T, id *natCacheIdentity, notice *pairCacheNotice, payload pairCachePayload) {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	notice.Sealed = id.pairSeal.Seal(nil, nil, data, pairAAD(notice))
}

func TestPairCacheEncryptionAndLifecycle(t *testing.T) {
	r := Request{ServerURL: "wss://cache.invalid/ws", Config: Config{Room: "pair-cache-test"}}
	identity := func(seed byte) *natCacheIdentity {
		return (&natCacheSeed{}).identity(r, pairCacheTestPlatform{seed: seed}, DevicePlatformCLI)
	}
	a, b, c := identity(1), identity(2), identity(3)
	now := time.Now()
	network := []byte("network-fingerprint")
	// The local wall clock differs from the Worker's clock by five hours.
	n := pairCacheNotice{Version: pairCacheVersion, Owner: pairOwner(a), PeerOwner: pairOwner(b),
		Revision: "ab/1", ServerNow: now.Add(-5 * time.Hour).UnixMilli(), received: now}
	payload := pairCachePayload{Revision: n.Revision, Local: "127.0.0.1:33000", Remote: "127.0.0.1:34000",
		Observed: "127.0.0.1:33000", Network: network, Round: 1, Trial: 1}
	sealPairForTest(t, a, &n, payload)
	if _, err := b.pairSeal.Open(nil, nil, n.Sealed, pairAAD(&n)); err == nil {
		t.Fatal("another device's seed decrypted the pair")
	}
	if _, err := a.seal.Open(nil, nil, n.Sealed, pairAAD(&n)); err == nil {
		t.Fatal("pair and NAT model encryption keys were shared")
	}
	store := &pairCacheStore{}
	store.put(n)
	ac := n
	ac.PeerOwner, ac.Revision = pairOwner(c), "ac/1"
	payload.Revision = ac.Revision
	sealPairForTest(t, a, &ac, payload)
	store.put(ac)
	ended := store.end(&n, n.Revision)
	if ended == nil || ended.EndAt < n.ServerNow || ended.EndAt > n.ServerNow+1000 || len(store.ends(n.Owner)) != 1 {
		t.Fatal("ending AB affected AC or used the local wall clock", ended)
	}
	deadline := store.entries[pairLocalKey(n.Owner, n.PeerOwner)].deadline
	store.put(n)
	if repeated := store.end(&n, n.Revision); *repeated != *ended ||
		!store.entries[pairLocalKey(n.Owner, n.PeerOwner)].deadline.Equal(deadline) {
		t.Fatal("a duplicate report renewed the ended pair")
	}
	fetched := n
	fetched.EndAt, fetched.ServerNow, fetched.received = ended.EndAt, ended.EndAt+1000, time.Now()
	restored, until, err := store.restore(a, &fetched, network)
	if err != nil || restored.Revision != n.Revision || until.After(deadline) {
		t.Fatal("the local copy did not preserve the original expiry", restored, until, err)
	}
	// A fresh Engine and fresh key objects recover only their own stored copy.
	if _, _, err := (&pairCacheStore{}).restore(identity(1), &fetched, network); err != nil {
		t.Fatal("persistent seed did not recover the Worker copy", err)
	}
	if _, _, err := store.restore(a, &fetched, []byte("another-network")); err == nil {
		t.Fatal("changed network reused the cached port")
	}
	wrongPair := fetched
	wrongPair.PeerOwner = pairOwner(c)
	if _, _, err := store.restore(a, &wrongPair, network); err == nil {
		t.Fatal("ciphertext was not bound to its peer")
	}
	workerEnd := fetched
	workerEnd.EndAt -= 1000
	store.observe(&workerEnd)
	shortened := store.entries[pairLocalKey(n.Owner, n.PeerOwner)].deadline
	store.observe(&fetched)
	if known := store.end(&n, n.Revision); known.EndAt != workerEnd.EndAt ||
		!store.entries[pairLocalKey(n.Owner, n.PeerOwner)].deadline.Equal(shortened) {
		t.Fatal("a later notice renewed the authoritative group expiry")
	}
	fetched.ServerNow = fetched.EndAt + pairCacheLifetime.Milliseconds()
	if _, _, err := store.restore(a, &fetched, network); err == nil {
		t.Fatal("expired pair was restored")
	}
	fresh := n
	fresh.Revision = "ab/2"
	payload.Revision = fresh.Revision
	sealPairForTest(t, a, &fresh, payload)
	store.put(fresh)
	if store.end(&n, n.Revision) != nil || !store.entries[pairLocalKey(n.Owner, n.PeerOwner)].deadline.IsZero() {
		t.Fatal("a late ending invalidated the replacement pair")
	}
	store.reject(&fresh)
	fresh.EndAt = fresh.ServerNow
	if _, _, err := store.restore(a, &fresh, network); err == nil {
		t.Fatal("a rejected pair was retried")
	}
}

func TestPairCacheReconnectBoundPorts(t *testing.T) {
	coordinators := []*iceCoordinator{roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")}
	platforms := []pairCacheTestPlatform{{seed: 1}, {seed: 2}}
	addresses := make([]string, 2)
	reserved := make([]net.PacketConn, 2)
	for i := range reserved {
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		reserved[i], addresses[i] = pc, pc.LocalAddr().String()
		t.Cleanup(func() { _ = pc.Close() })
	}
	for _, pc := range reserved {
		_ = pc.Close()
	}
	for i, coordinator := range coordinators {
		coordinator.desired.Config.ICE.InterfaceAllowlist = nil
		coordinator.auth = newPeerAuthentication(coordinator)
		id := (&natCacheSeed{}).identity(coordinator.request(), platforms[i], DevicePlatformCLI)
		coordinator.cacheIdentity.Store(id)
	}
	peers, attempts := make([]*icePeer, 2), make([]*iceAttempt, 2)
	for i, coordinator := range coordinators {
		other := coordinators[1-i]
		ready := peerAuthTestReady(coordinator, other, iceSignalMessage{})
		ready.DirectStage, ready.DirectOrder, ready.RetryAfterMS = "pair", directOrderICEFirst, 0
		state := &peerAuthState{peer: other.auth.local, session: "cccccccccccccccccccccccccccccccc",
			key: bytes.Repeat([]byte{7}, 32), confirmed: true, seen: map[uint64]bool{}}
		ready.authState = state
		coordinator.auth.bindings[authTransportKey(ready)] = state
		now := time.Now()
		notice := &pairCacheNotice{Version: pairCacheVersion, Owner: pairOwner(coordinator.cacheIdentity.Load()),
			PeerOwner: pairOwner(other.cacheIdentity.Load()), Revision: "previous/1", EndAt: now.Add(-20 * time.Second).UnixMilli(),
			ServerNow: now.UnixMilli(), received: now}
		network, _ := cacheNetwork(coordinator.ctx, platforms[i], coordinator.request().Config.ICE)
		if len(network) == 0 {
			t.Fatal("loopback fixture has no stable cache network")
		}
		sealPairForTest(t, coordinator.cacheIdentity.Load(), notice, pairCachePayload{Revision: notice.Revision,
			Local: addresses[i], Remote: addresses[1-i], Observed: addresses[i], Network: network})
		ready.PairCache = notice
		ctx, cancel := context.WithCancel(coordinator.ctx)
		t.Cleanup(cancel)
		attempts[i] = &iceAttempt{ctx: ctx, cancel: cancel, ready: ready, events: make(chan iceSignalMessage, 4), failed: make(chan error, 1)}
		peers[i] = &icePeer{coordinator: coordinator, ctx: coordinator.ctx, ready: ready, online: true, pending: attempts[i]}
	}
	resumed := *attempts[0]
	resumed.ctx, resumed.cancel = context.WithCancel(coordinators[0].ctx)
	resumed.ready.DirectStage = "ice"
	peers[0].ready, peers[0].pending = resumed.ready, &resumed
	peers[0].attempt(&resumed)
	select {
	case message := <-coordinators[0].sink.messages:
		if message.Type != "transport_restart" || message.Reason != "retry" || message.ExpectedGeneration != resumed.ready.TransportGeneration {
			t.Fatal("a rebuilt coordinator did not select cache recovery first", message)
		}
	default:
		t.Fatal("a rebuilt coordinator started ordinary ICE before cache recovery")
	}
	peers[0].ready, peers[0].pending = attempts[0].ready, attempts[0]
	peers[0].requestedGeneration = 0
	for _, attempt := range attempts {
		attempt.process = (&natProcessRecorder{}).begin(attempt.ready)
	}
	// Deliver PAKE-authenticated readiness after the old total budget would expire.
	// The UDP, QUIC and mux handshakes must still have time to complete.
	routeCtx, stopRoutes := context.WithCancel(context.Background())
	var routes sync.WaitGroup
	for i, coordinator := range coordinators {
		routes.Go(func() {
			for {
				select {
				case <-routeCtx.Done():
					return
				case message := <-coordinator.sink.messages:
					if message.Type == "pair_cache" {
						if opened, ok := coordinators[1-i].auth.open(message); ok {
							select {
							case <-routeCtx.Done():
								return
							case <-time.After(2200 * time.Millisecond):
							}
							attempts[1-i].events <- opened
						}
					}
				}
			}
		})
	}
	t.Cleanup(func() { stopRoutes(); routes.Wait() })
	type result struct {
		side int
		live *liveICETransport
		err  error
	}
	results := make(chan result, 2)
	for i, peer := range peers {
		go func() {
			live, err := peer.reconnectPair(attempts[i], platforms[i], coordinators[i].request().Config)
			results <- result{i, live, err}
		}()
	}
	lives := make([]*liveICETransport, 2)
	for range peers {
		got := <-results
		if got.live != nil {
			lives[got.side] = got.live
			t.Cleanup(got.live.close)
		}
		if got.err != nil {
			t.Fatal("cached loopback reconnect failed", got.side, got.err)
		}
		if got.live.quic.Conn.LocalAddr().String() != addresses[got.side] ||
			got.live.session.RemoteAddr().String() != addresses[1-got.side] ||
			got.live.mux.peerCacheOwner != pairOwner(coordinators[1-got.side].cacheIdentity.Load()) {
			t.Fatal("reconnect changed the socket or skipped authenticated peer identity")
		}
		trace := attempts[got.side].process.owner.snapshot(0)
		run := trace.Attempts[0]
		if run.Phase != "pair" || run.Stage != "connected" || len(run.Sockets) != 1 || len(run.Rounds) != 1 {
			t.Fatal("reconnect omitted its phase, stage, socket or round", run)
		}
		socket, round := run.Sockets[0], run.Rounds[0]
		if socket.Role != "business" || socket.BoundAddress != addresses[got.side] || socket.State != "selected" ||
			socket.Target != addresses[1-got.side] || socket.MappedAddress != got.live.mux.observedLocalAddress ||
			!slices.Equal(round.Targets, []string{addresses[1-got.side]}) || round.SelectedSocket != socket.ID {
			t.Fatal("reconnect details did not identify its actual endpoints and selected socket", socket, round)
		}
		diagnostic := round.Diagnostic
		if diagnostic == nil || diagnostic.Mode != "pair" || diagnostic.Stage != "connected" ||
			diagnostic.Sockets != 1 || !diagnostic.QUICEstablished || diagnostic.Error != "" ||
			diagnostic.LocalAddress != addresses[got.side] || diagnostic.TargetFirst != addresses[1-got.side] {
			t.Fatal("reconnect omitted its completed packet statistics", diagnostic)
		}
		if trace.EventsDropped == 0 && (socket.ProbesSent != diagnostic.ProbesSent || socket.ACKsReceived != diagnostic.ACKsReceived) {
			t.Fatal("socket packet counts differ from the round statistics", socket, diagnostic)
		}
		var stages []string
		for _, event := range trace.Events {
			if event.Kind == "stage" {
				stages = append(stages, event.Stage)
			}
			if event.Kind == "probe_sent" || event.Kind == "ack_received" {
				if event.SocketID != socket.ID || event.BoundAddress != socket.BoundAddress {
					t.Fatal("reconnect packet did not identify its bound socket", event)
				}
			}
		}
		for _, stage := range []string{"pair_cache", "binding", "pair_ready", "udp", "mux", "connected"} {
			if !slices.Contains(stages, stage) {
				t.Fatal("reconnect omitted a progress stage", stage, stages)
			}
		}
	}
	stopRoutes()
	routes.Wait()
	// An occupied old port must return immediately to the coordinated fallback.
	blocked := *attempts[0]
	blocked.ctx, blocked.cancel = context.WithCancel(coordinators[0].ctx)
	t.Cleanup(blocked.cancel)
	blocked.process = (&natProcessRecorder{}).begin(blocked.ready)
	if _, err := peers[0].reconnectPair(&blocked, platforms[0], coordinators[0].request().Config); err == nil {
		t.Fatal("an occupied cached port was rebound")
	}
	peers[0].pending = &blocked
	peers[0].failed(&blocked, &Fault{Code: "peer_identity_mismatch", Message: "stale cached endpoint"})
	failedRun := blocked.process.owner.snapshot(0).Attempts[0]
	if failedRun.State != "failed" || failedRun.Stage != "binding" || len(failedRun.Sockets) != 0 || len(failedRun.Rounds) != 1 ||
		failedRun.Rounds[0].Diagnostic == nil || !strings.Contains(failedRun.Rounds[0].Diagnostic.Error, "rebind cached socket") {
		t.Fatal("occupied cached port did not retain its failure stage and reason", failedRun)
	}
	select {
	case message := <-coordinators[0].sink.messages:
		if message.Type != "transport_restart" || message.Reason != "pair_failed" || peers[0].terminal {
			t.Fatal("cache failure blocked ordinary ICE", message)
		}
	default:
		t.Fatal("cache failure did not request bilateral fallback")
	}
	for i, live := range lives {
		peers[i].persistPair(attempts[i], live)
		live.close()
		if run := attempts[i].process.owner.snapshot(0).Attempts[0]; run.Sockets[0].State != "closed" {
			t.Fatal("closing the reconnected transport left its socket selected", run.Sockets[0])
		}
		if len(coordinators[i].pairs.ends(pairOwner(coordinators[i].cacheIdentity.Load()))) != 1 {
			t.Fatal("closing the reconnected transport did not report end_at")
		}
	}
}
