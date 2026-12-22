package core

import "testing"

func TestICESnapshotSortsPeersByDeviceAndTransport(t *testing.T) {
	c := &iceCoordinator{peers: map[string]*icePeer{
		"transport-z": {coordinator: nil, stats: PeerTransportSnapshot{PeerID: "device-b", TransportID: "transport-z"}},
		"transport-a": {coordinator: nil, stats: PeerTransportSnapshot{PeerID: "device-a", TransportID: "transport-a"}},
		"transport-y": {coordinator: nil, stats: PeerTransportSnapshot{PeerID: "device-b", TransportID: "transport-y"}},
	}}
	for _, peer := range c.peers {
		peer.coordinator = c
	}
	got := c.snapshot()
	want := []struct{ peer, transport string }{
		{peer: "device-a", transport: "transport-a"},
		{peer: "device-b", transport: "transport-y"},
		{peer: "device-b", transport: "transport-z"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d peers, want %d", len(got), len(want))
	}
	for i, expected := range want {
		if got[i].PeerID != expected.peer || got[i].TransportID != expected.transport {
			t.Fatalf("peer %d: got %s/%s, want %s/%s", i, got[i].PeerID, got[i].TransportID, expected.peer, expected.transport)
		}
	}
}

func TestICESnapshotAuthenticationPreservesWorkingTransport(t *testing.T) {
	c, peer := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	c.auth, peer.auth = newPeerAuthentication(c), newPeerAuthentication(peer)
	m := peerAuthTestReady(c, peer, peer.memberDeclaration(peer.request(), 1))
	m.RoomControl, m.TransportGeneration = true, 2
	if c.auth.authorize(&m) {
		t.Fatal("fixture skipped authentication")
	}
	p := &icePeer{coordinator: c, stats: PeerTransportSnapshot{PeerID: "b", TransportID: m.TransportID, Generation: 1,
		State: "connecting", BytesSent: 7}}
	c.peers[m.TransportID] = p
	if views := c.snapshot(); len(views) != 1 || views[0].State != "authenticating" || views[0].Generation != 2 {
		t.Fatal("authentication duplicated or hid an inactive transport", views)
	}
	p.stats.Generation = 3
	if views := c.snapshot(); len(views) != 1 || views[0].State != "connecting" || views[0].Generation != 3 {
		t.Fatal("old authentication replaced a newer connection attempt", views)
	}
	p.stats.Generation = 1
	for _, state := range []string{"active", "switching"} {
		p.stats.State = state
		if views := c.snapshot(); len(views) != 1 || views[0].State != state || views[0].Generation != 1 || views[0].BytesSent != 7 {
			t.Fatal("authentication replaced a working transport", views)
		}
	}
	c.auth.states[peer.auth.local].confirmed = true
	if !c.auth.authorize(&m) {
		t.Fatal("confirmed fixture was not admitted")
	}
	p.stats.State, p.stats.Generation = "connecting", 2
	if views := c.snapshot(); len(views) != 1 || views[0].State != "connecting" || views[0].Generation != 2 {
		t.Fatal("admitted transport retained authentication progress", views)
	}
}
