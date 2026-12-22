package core

import (
	"encoding/json"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRoomDiscoveryBeforeMappingAndAfterWithdrawal(t *testing.T) {
	url, _ := actualWorkerFixture(t)
	echo, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echo.Close() })
	go func() {
		for {
			conn, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	host, guest := NewEngine(Options{RetryNetwork: true}), NewEngine(Options{RetryNetwork: true})
	t.Cleanup(func() { _ = guest.Close(); _ = host.Close() })
	r := iceFixtureRequest(url, "host")
	r.Config.Provide = []Provide{{ID: "minecraft.test", Service: ServiceEndpoint{"tcp", "127.0.0.1", echo.Addr().(*net.TCPAddr).Port}}}
	r.Config.Consume = nil
	if err := host.Start(r); err != nil {
		t.Fatal(err)
	}
	g := iceFixtureRequest(url, "guest")
	g.Config.Provide, g.Config.Consume = nil, nil
	if err := guest.Start(g); err != nil {
		t.Fatal(err)
	}
	s := waitSnapshot(t, guest, func(s Snapshot) bool { return s.Room != nil && s.Room.DiscoverySupported })
	if len(s.Room.Services) != 0 {
		t.Fatal("ordinary registration was advertised without opt-in")
	}
	r.Config.Provide[0].Discovery = "minecraft"
	r.Config.Provide[0].Minecraft = MinecraftMetadata{Description: "海岛世界", Version: "1.20.1", Online: 1, Max: 20}
	if err := host.ApplyConfig(r); err != nil {
		t.Fatal(err)
	}
	s = waitSnapshot(t, guest, func(s Snapshot) bool {
		guest.RequestServiceDiscovery()
		return s.Room != nil && len(s.Room.Services) == 1
	})
	if s.Room.Services[0].DeviceName != "host" || s.Room.Services[0].ID != "minecraft.test" || s.Room.Services[0].Kind != "minecraft" || len(s.PeerTransports) != 0 {
		t.Fatalf("discovery opened a transport or lost identity: %+v", s)
	}
	if s.Room.Services[0].Minecraft != r.Config.Provide[0].Minecraft {
		t.Fatal("world metadata lost", s.Room.Services)
	}
	s.Room.Services[0].ID = "modified"
	if guest.Snapshot().Room.Services[0].ID != "minecraft.test" {
		t.Fatal("snapshot aliases directory")
	}
	port := unusedTCPPort(t)
	g.Config.Consume = []Consume{{ID: "minecraft.test", Expose: HostPort{"127.0.0.1", port}}}
	if err := guest.ApplyConfig(g); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, guest, func(s Snapshot) bool {
		return len(s.Mappings) == 1 && s.Mappings[0].State == "active" && s.Mappings[0].Listener != nil && s.Mappings[0].Listener.State == "ready"
	})
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("minecraft-discovery")); err != nil {
		t.Fatal(err)
	}
	data := make([]byte, len("minecraft-discovery"))
	if _, err := io.ReadFull(conn, data); err != nil || string(data) != "minecraft-discovery" {
		t.Fatalf("discovered TCP service: %q, %v", data, err)
	}
	before := guest.Snapshot().PeerTransports[0].Generation
	r.Config.Provide[0].Minecraft.Online = 2
	if err := host.ApplyConfig(r); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, guest, func(s Snapshot) bool {
		return s.Room != nil && len(s.Room.Services) == 1 && s.Room.Services[0].Minecraft.Online == 2
	})
	if guest.Snapshot().PeerTransports[0].Generation != before {
		t.Fatal("player count update restarted transport")
	}
	r.Config.Provide[0].Discovery = ""
	r.Config.Provide[0].Minecraft = MinecraftMetadata{}
	if err := host.ApplyConfig(r); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, guest, func(s Snapshot) bool { return s.Room != nil && len(s.Room.Services) == 0 })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("still-registered")); err != nil {
		t.Fatal(err)
	}
	data = make([]byte, len("still-registered"))
	if _, err := io.ReadFull(conn, data); err != nil || string(data) != "still-registered" {
		t.Fatalf("withdrawing discovery broke the mapping: %q, %v", data, err)
	}
}

func TestRoomDiscoveryAuthenticatesOnlyOnRequest(t *testing.T) {
	a, b, c, d, f := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b"), roomTestCoordinator(t, "c"), roomTestCoordinator(t, "d"), roomTestCoordinator(t, "f")
	b.desired.Config.Provide = []Provide{{ID: "world", Service: ServiceEndpoint{"tcp", "127.0.0.1", 25565}, Discovery: "minecraft"}}
	c.desired.Config.Provide = []Provide{{ID: "private", Service: ServiceEndpoint{"tcp", "127.0.0.1", 25566}}}
	f.desired.Config.Provide = b.desired.Config.Provide
	var members []voiceRoomMember
	for _, peer := range []*iceCoordinator{a, b, c, d, f} {
		peer.auth = newPeerAuthentication(peer)
		member := peer.room.directory[peer.deviceID()]
		member.Services = discoveryServices(peer.request().Config.Provide)
		member.Declaration = peer.memberDeclaration(peer.request(), 1).DiscoveryDeclaration
		if peer == b {
			// The signed publication must work even if Worker omits unsigned hints.
			member.Services = nil
		}
		if peer == d {
			member.Services = discoveryServices(b.request().Config.Provide)
		}
		if peer == f {
			invalid := *member.Declaration
			invalid.Body += "AA"
			member.Declaration = &invalid
		}
		members = append(members, member)
	}
	message := iceSignalMessage{SignalMessage: SignalMessage{Type: "room_state"}, StateRevision: 1, RoomState: members}
	if !a.room.installDirectory(&message, nil) {
		t.Fatal("fixture directory was rejected")
	}
	if err := a.handle(message, a.request(), a.platform); err != nil {
		t.Fatal(err)
	}
	request := a.request()
	e := NewEngine(Options{})
	e.request, e.run = &request, &engineRun{ice: a}
	for i := 0; i < 3; i++ {
		snapshot := e.Snapshot()
		if len(snapshot.PeerTransports) != 0 || snapshot.Room == nil || len(snapshot.Room.Services) != 0 {
			t.Fatal("idle directory created a connection or exposed unverified services", snapshot)
		}
	}
	a.auth.retry(time.Now().Add(5 * time.Second))
	if len(a.auth.states) != 0 || len(a.auth.pending) != 0 || len(a.auth.bindings) != 0 || len(a.sink.messages) != 0 {
		t.Fatal("room state or passive snapshots started authentication")
	}
	e.RequestServiceDiscovery()
	e.RequestServiceDiscovery()
	if len(a.auth.states) != 1 || a.auth.states[b.auth.local] == nil || a.auth.starts != 1 || len(a.auth.pending) != 0 || len(a.peers) != 0 {
		t.Fatal("explicit discovery authenticated idle peers or created a transport")
	}
	if snapshot := e.Snapshot(); len(snapshot.Room.Services) != 0 || len(snapshot.PeerTransports) != 0 {
		t.Fatal("discovery exposed unverified services or created a connection progress entry")
	}
	exchangePeerAuth(t, []*iceCoordinator{a, b}, false)
	snapshot := e.Snapshot()
	if len(snapshot.PeerTransports) != 0 || len(snapshot.Room.Services) != 1 || snapshot.Room.Services[0].DeviceName != "b" || snapshot.Room.Services[0].ID != "world" {
		t.Fatal("explicit discovery lost the authenticated world or created a transport", snapshot)
	}
	// An ordinary service still authenticates its target when a mapping is needed.
	a.desired.Config.Consume = []Consume{{ID: "private", Expose: HostPort{"127.0.0.1", 25567}}}
	ready := peerAuthTestReady(a, c, c.memberDeclaration(c.request(), 1))
	ready.Mappings = []peerMappingRecord{{Key: "private", ID: "private", Provider: "c", Consumer: "a", Service: c.desired.Config.Provide[0].Service, Expose: a.desired.Config.Consume[0].Expose}}
	if a.auth.authorize(&ready) || a.auth.states[c.auth.local] == nil || len(a.auth.states) != 2 || len(a.auth.pending) != 1 || len(a.peers) != 0 {
		t.Fatal("mapping did not authenticate only its target before transport admission")
	}
	if snapshot := e.Snapshot(); len(snapshot.PeerTransports) != 1 || snapshot.PeerTransports[0].PeerID != "c" ||
		snapshot.PeerTransports[0].State != "authenticating" || snapshot.PeerTransports[0].MappingCount != 1 {
		t.Fatal("connection progress included idle devices or lost the mapping target", snapshot.PeerTransports)
	}
}

func TestRoomDiscoveryWithdrawalRejectsOlderDeclaration(t *testing.T) {
	a, b := roomTestCoordinator(t, "a"), roomTestCoordinator(t, "b")
	b.desired.Config.Provide = []Provide{{ID: "world", Service: ServiceEndpoint{"tcp", "127.0.0.1", 25565}, Discovery: "minecraft"}}
	a.auth, b.auth = newPeerAuthentication(a), newPeerAuthentication(b)
	peer := b.auth.local
	a.auth.states[peer] = &peerAuthState{peer: peer, confirmed: true, created: time.Now()}
	published := b.memberDeclaration(b.request(), 1).DiscoveryDeclaration
	b.desired.Config.Provide = nil
	withdrawn := b.memberDeclaration(b.request(), 1).DiscoveryDeclaration
	deliver := func(revision uint64, declaration *roomFrame) {
		member := b.room.directory["b"]
		member.Declaration = declaration
		member.Services = []ServiceAdvertisement{}
		message := iceSignalMessage{SignalMessage: SignalMessage{Type: "room_state"}, StateRevision: revision,
			RoomState: []voiceRoomMember{a.room.directory["a"], member}}
		if !a.room.installDirectory(&message, nil) {
			t.Fatal("fixture directory was rejected")
		}
		if err := a.handle(message, a.request(), a.platform); err != nil {
			t.Fatal(err)
		}
	}
	deliver(1, published)
	if len(a.room.snapshot().Services) != 1 {
		t.Fatal("fixture publication was not visible")
	}
	deliver(2, withdrawn)
	// A newer Worker directory can contain an older signed publication. Reading
	// a snapshot between these updates would hide the missing revision tracking.
	deliver(3, published)
	if got := a.room.snapshot().Services; len(got) != 0 {
		t.Fatalf("withdrawn world reappeared: %+v", got)
	}
}

func TestMinecraftMetadataValidationAndValueIsolation(t *testing.T) {
	good := MinecraftMetadata{Description: "海岛", Version: "1.20.1", Online: 2, Max: 20}
	for _, mutate := range []func(*MinecraftMetadata){
		func(m *MinecraftMetadata) { m.Description = strings.Repeat("界", 65) },
		func(m *MinecraftMetadata) { m.Version = "" }, func(m *MinecraftMetadata) { m.Version = strings.Repeat("a", 33) },
		func(m *MinecraftMetadata) { m.Description = "a\nb" }, func(m *MinecraftMetadata) { m.Online = -1 },
		func(m *MinecraftMetadata) { m.Max = 1000001 },
	} {
		m := good
		mutate(&m)
		cfg := validConfig()
		cfg.Provide[0].Discovery = "minecraft"
		cfg.Provide[0].Minecraft = m
		if cfg.Validate() == nil || validServiceAdvertisements([]ServiceAdvertisement{{ID: "world", Protocol: "tcp", Kind: "minecraft", Minecraft: m}}) {
			t.Fatal("invalid metadata accepted", m)
		}
	}
	if validMinecraftMetadata(good, "") {
		t.Fatal("ordinary service accepted world details")
	}
	data, err := json.Marshal(ServiceAdvertisement{ID: "world", Protocol: "tcp", Kind: "minecraft"})
	if err != nil || strings.Contains(string(data), `"minecraft":`) {
		t.Fatal("legacy directory gained metadata", string(data), err)
	}
	c := roomTestCoordinator(t, "a")
	member := c.room.directory["a"]
	member.Services = []ServiceAdvertisement{{ID: "world", Protocol: "tcp", Kind: "minecraft", Minecraft: good}}
	c.room.directory["a"] = member
	s := c.room.snapshot()
	s.Services[0].Minecraft.Online = 99
	if c.room.snapshot().Services[0].Minecraft != good {
		t.Fatal("metadata aliases directory")
	}
}

func TestServiceAdvertisementsRejectInvalidDirectory(t *testing.T) {
	for _, items := range [][]ServiceAdvertisement{
		{{ID: "", Protocol: "tcp"}}, {{ID: "world", Protocol: "http"}},
		{{ID: "world", Protocol: "tcp"}, {ID: "world", Protocol: "udp"}},
		{{ID: "bad id", Protocol: "tcp"}}, {{ID: "world", Protocol: "udp", Kind: "minecraft"}},
		{{ID: "world", Protocol: "tcp", Kind: "unknown"}}, make([]ServiceAdvertisement, 65),
	} {
		if validServiceAdvertisements(items) {
			t.Fatalf("accepted %+v", items)
		}
	}
}

func TestRoomDiscoverySnapshotIsolationAndNewRuntime(t *testing.T) {
	c := roomTestCoordinator(t, "a")
	member := c.room.directory["a"]
	member.Services = []ServiceAdvertisement{{ID: "world", Protocol: "tcp", Kind: "minecraft"}, {ID: "private", Protocol: "tcp"}}
	c.room.directory["a"] = member
	snapshot := c.room.snapshot()
	if len(snapshot.Services) != 1 {
		t.Fatal("unmarked legacy directory entries were exposed")
	}
	snapshot.Members[0].Services[0].ID = "mutated"
	if c.room.snapshot().Services[0].ID != "world" {
		t.Fatal("snapshot mutated directory")
	}
	c.room.bindPeer("a", "new-runtime", "new-fingerprint", CoreVersion, "")
	if len(c.room.snapshot().Services) != 0 {
		t.Fatal("new runtime inherited stale services")
	}
}
