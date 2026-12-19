package core

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"hole/core/natprobe"
)

func TestNATCacheIdentityAndNetwork(t *testing.T) {
	t.Setenv("HOLE_NAT_CACHE_DIR", filepath.Join(t.TempDir(), "state"))
	r := engineRequest()
	identity := func() *natCacheIdentity {
		return new(natCacheSeed).identity(r, DefaultPlatform{}, DevicePlatformCLI)
	}
	first := identity()
	r.Config.DeviceName = "renamed"
	second := identity()
	if !bytes.Equal(first.sign, second.sign) {
		t.Fatal("restart or rename changed the cache identity")
	}
	r.Config.Room += "2"
	other := identity()
	if bytes.Equal(first.sign, other.sign) {
		t.Fatal("room scope lost")
	}

	sampled := time.Now().Add(-8 * time.Minute)
	m := NATSnapshot{Status: "complete", Type: "symmetric", MappingBehavior: "endpoint_dependent", ProbedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Epoch: 1, PublicIP: "198.51.100.1", PortStep: 2, LastMappingPort: 64000, AllocationScope: "cross_socket"}
	n := &natCacheNotice{TTL: 1800}
	cache := &punchCache{id: first, notice: n, network: []byte("a"), runtime: "first", epoch: 1}
	win := cache.success(m, 1, 1)
	if len(win.Sealed) == 0 {
		t.Fatal("missing sealed model")
	}
	n.Sealed, n.Revision, n.ExpiresAt = win.Sealed, "rev", time.Now().Add(25*time.Minute).UnixMilli()
	if _, ok := cache.restore(); !ok {
		t.Fatal("continuous runtime required a redundant probe")
	}
	cache.id, cache.runtime, cache.epoch = second, "second", 2
	if _, ok := cache.restore(); ok {
		t.Fatal("reused across restart without an exit observation")
	}
	cache.exits = []string{m.PublicIP}
	got, ok := cache.restore()
	if !ok || got.LastMappingPort != 0 || got.Epoch != 2 || got.CacheUntil != n.ExpiresAt {
		t.Fatalf("restore: %+v", got)
	}
	plan, err := makeNATPunchPlan(netip.MustParseAddrPort("198.51.100.1:31001"), got, "fixed", 4, 20)
	if err != nil || plan.Target != 31005 {
		t.Fatal("cached steps must start from the current calibration", err)
	}
	got.LastMappingPort = plan.Port
	if _, err := makeNATPunchPlan(netip.MustParseAddrPort("198.51.100.1:31002"), got, "fixed", 4, 20); err == nil {
		t.Fatal("ignored a changed step")
	}
	got.ProbedAt = sampled.UTC().Format(time.RFC3339Nano)
	got.CacheUntil = sampled.Add(30 * time.Minute).UnixMilli()
	n.Sealed = cache.success(got, 2, 1).Sealed
	if saved, ok := cache.restore(); !ok || saved.CacheUntil != got.CacheUntil {
		t.Fatal("hit renewed TTL or inherited the diagnostic lifetime")
	}
	checkMiss := func(c punchCache) {
		t.Helper()
		if _, ok := c.restore(); ok {
			t.Fatal("unexpected cache hit")
		}
	}
	bad := *cache
	bad.id = other
	checkMiss(bad)
	bad = *cache
	bad.network = []byte("b")
	checkMiss(bad)
	bad = *cache
	bad.exits = []string{"203.0.113.7"}
	if merged, ok := bad.restore(); !ok || len(merged.IPEvidence) != 2 {
		t.Fatal("same network epoch failed to learn a rotating exit")
	}
	bad.epoch++
	checkMiss(bad)
	n.TTL = 60
	checkMiss(*cache)
	n.TTL = 1800
	n.Sealed[0] ^= 1
	checkMiss(*cache)
}

func TestNATCachePool(t *testing.T) {
	c := &punchCache{exits: []string{"198.51.100.1", "198.51.100.1"}}
	m := NATSnapshot{Status: "complete", MappingBehavior: "endpoint_independent", NoPAT: "suspected", PortPreservation: "preserved",
		SingleExit: natprobe.IPEvidence{IP: "198.51.100.1", Ports: 1, Targets: 3, Trend: "stable"}}
	c.mergeICE(&m)
	s := &natPunchSession{local: m, remote: NATSnapshot{Status: "complete", MappingBehavior: "endpoint_dependent", Type: "symmetric"}, mode: "single"}
	if !conePoolPossible(s) || conePoolPair(s) {
		t.Fatal("one IP is not a pool")
	}
	observeCalibration(&s.local, &natPunchPlan{IP: "198.51.100.2"})
	if !conePoolPair(s) || !slices.Equal(conePoolCandidates(s.local, "198.51.100.2"), []string{"198.51.100.1"}) {
		t.Fatal("calibration did not complete the pool")
	}
	if s.local.IPEvidence[1].Targets != 3 {
		t.Fatal("discarded the first exit's actual observations")
	}
	for i := 1; i < 40; i++ {
		observeExit(&s.local, net.IPv4(198, 51, 100, byte(i)).String())
	}
	if len(s.local.IPEvidence) != maxCacheExits || s.local.IPEvidence[0].IP != "198.51.100.39" {
		t.Fatal("pool bound or recency lost")
	}
}

// Let Pion collect real STUN observations from the same simulated NAT as the
// predictor. A host candidate cannot directly reach the other private network.
type cacheSimPlatform struct {
	*punchSimPlatform
	installation string
}

func (p cacheSimPlatform) NATCacheKey(scope string) ([]byte, error) {
	key := sha256.Sum256([]byte(scope + p.nat.ip.String() + p.installation))
	return key[:], nil
}

func (p cacheSimPlatform) InterfaceSnapshots(context.Context) ([]InterfaceSnapshot, error) {
	return []InterfaceSnapshot{{Name: "wan", Up: true, Addresses: []string{net.IPv4(10, 0, byte(p.nat.index), 1).String()}}}, nil
}

func (p cacheSimPlatform) ListenPacket(ctx context.Context, network, address string) (net.PacketConn, error) {
	pc, err := p.punchSimPlatform.ListenPacket(ctx, network, address)
	if err != nil {
		return nil, err
	}
	return cacheSimUDP{pc.(*simSocket)}, nil
}

type cacheSimUDP struct{ *simSocket }

func (s cacheSimUDP) RemoteAddr() net.Addr                              { return nil }
func (s cacheSimUDP) SetReadBuffer(int) error                           { return nil }
func (s cacheSimUDP) SetWriteBuffer(int) error                          { return nil }
func (s cacheSimUDP) Read(b []byte) (int, error)                        { n, _, err := s.ReadFrom(b); return n, err }
func (s cacheSimUDP) Write([]byte) (int, error)                         { return 0, net.ErrClosed }
func (s cacheSimUDP) WriteToUDP(b []byte, to *net.UDPAddr) (int, error) { return s.WriteTo(b, to) }
func (s cacheSimUDP) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	n, addr, err := s.ReadFrom(b)
	udp, _ := addr.(*net.UDPAddr)
	return n, udp, err
}
func (s cacheSimUDP) ReadMsgUDP(b, oob []byte) (int, int, int, *net.UDPAddr, error) {
	n, addr, err := s.ReadFromUDP(b)
	return n, 0, 0, addr, err
}
func (s cacheSimUDP) WriteMsgUDP(b, oob []byte, to *net.UDPAddr) (int, int, error) {
	n, err := s.WriteTo(b, to)
	return n, 0, err
}

func TestNATCacheRestartActualWorker(t *testing.T) {
	server, hibernate := actualWorkerFixture(t)
	n, _, _ := simulatedNATs([2]int{2, 2}, [2]int{}, 0)
	ra, rb := iceFixtureRequest(server, "alpha"), iceFixtureRequest(server, "beta")
	ra.Config.Provide = []Provide{{ID: "one", Service: ServiceEndpoint{"tcp", "127.0.0.1", unusedTCPPort(t)}}}
	rb.Config.Consume = []Consume{{ID: "one", Expose: HostPort{"127.0.0.1", unusedTCPPort(t)}}}
	for _, r := range []*Request{&ra, &rb} {
		r.Config.ICE = ICEConfig{STUNURLs: []string{"stun:192.0.2.1:3478"}, NATSTUNURLs: []string{"stun:192.0.2.1:3478", "stun:192.0.2.2:3478", "stun:192.0.2.3:3478"}, PortMapping: "off", DirectProbeTimeout: ConfigDuration(time.Second)}
	}
	var installations [2]string
	connect := func(hits [2]bool) {
		var engines []*Engine
		for i, r := range []Request{ra, rb} {
			e := NewEngine(Options{Platform: cacheSimPlatform{&punchSimPlatform{nat: n.sides[i]}, installations[i]}})
			defer e.Close()
			if err := e.Start(r); err != nil {
				t.Fatal(err)
			}
			engines = append(engines, e)
		}
		for i, e := range engines {
			s := waitSnapshotWithin(t, e, 12*time.Second, func(s Snapshot) bool {
				return len(s.PeerTransports) == 1 && s.PeerTransports[0].State == "active" && s.PeerTransports[0].PathType == "direct"
			})
			peer := s.PeerTransports[0]
			process := e.NATPunchProcess(peer.TransportID, 0)
			var stages []string
			var generation uint64
			for _, event := range process.Events {
				if event.Stage != "" {
					stages = append(stages, event.Stage)
				}
				if event.Stage == "cache_hit" || event.Stage == "cache_miss" {
					generation = event.Generation
				}
			}
			if slices.Contains(stages, "cache_hit") != hits[i] || slices.Contains(stages, "model_refresh") == hits[i] || !slices.Contains(stages, "calibration_wait") || len(peer.PunchDiagnostics) == 0 {
				t.Fatalf("side %d expected hit=%v stages=%v", i, hits[i], stages)
			}
			for _, attempt := range process.Attempts {
				if attempt.Generation != generation {
					continue
				}
				if hits[i] {
					if attempt.Discovery != nil {
						t.Fatal("cache hit displayed unrelated NAT sampling")
					}
				} else if attempt.Discovery == nil || len(attempt.Discovery.Attempts) == 0 || !slices.ContainsFunc(attempt.Discovery.Events, func(e NATPunchProcessEvent) bool { return e.Kind == "stun_packet" }) {
					t.Fatal("foreground STUN sampling was missing from discovery")
				}
			}
		}
	}
	connect([2]bool{false, false})
	hibernate()
	ra.Config.DeviceName = "renamed"
	connect([2]bool{true, true})
	installations[1] = "reinstalled"
	connect([2]bool{true, false})
}
