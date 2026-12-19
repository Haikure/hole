package core

import (
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

type failedServiceObserver struct {
	DefaultPlatform
	target string
	calls  chan struct{}
}

type failedUDPServiceObserver struct {
	DefaultPlatform
	target  string
	stage   string
	failing atomic.Bool
}

func (p *failedUDPServiceObserver) ResolveUDP(ctx context.Context, target string) (*net.UDPAddr, error) {
	if p.failing.Load() && p.stage == "open" && target == p.target {
		return nil, &net.DNSError{Err: "fixture lookup failed", Name: target, IsNotFound: true}
	}
	return p.DefaultPlatform.ResolveUDP(ctx, target)
}

func (p *failedUDPServiceObserver) DialUDP(ctx context.Context, target *net.UDPAddr) (*net.UDPConn, error) {
	if p.failing.Load() && p.stage == "dial" && target.String() == p.target {
		return nil, &net.OpError{Op: "dial", Net: "udp", Addr: target, Err: syscall.ECONNREFUSED}
	}
	return p.DefaultPlatform.DialUDP(ctx, target)
}

func TestUDPServiceFailureReachesBothEndpointsAndRecovers(t *testing.T) {
	for _, stage := range []string{"open", "dial", "read"} {
		t.Run(stage, func(t *testing.T) {
			server, _ := actualWorkerFixture(t)
			startEcho := func(port int) net.PacketConn {
				conn, err := net.ListenPacket("udp4", endpointString("127.0.0.1", port))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = conn.Close() })
				go func() {
					var data [128]byte
					for {
						n, addr, err := conn.ReadFrom(data[:])
						if err != nil {
							return
						}
						_, _ = conn.WriteTo(data[:n], addr)
					}
				}()
				return conn
			}
			goodEcho := startEcho(0)
			badPort := unusedUDPPort(t)
			if stage != "read" {
				startEcho(badPort)
			}
			observer := &failedUDPServiceObserver{target: endpointString("127.0.0.1", badPort), stage: stage}
			observer.failing.Store(true)
			provider, consumer := NewEngine(Options{Platform: observer, RetryNetwork: true}), NewEngine(Options{RetryNetwork: true})
			defer provider.Close()
			defer consumer.Close()
			a, b := iceFixtureRequest(server, "alpha"), iceFixtureRequest(server, "beta")
			a.Config.Provide = []Provide{
				{ID: "bad", Service: ServiceEndpoint{"udp", "127.0.0.1", badPort}},
				{ID: "good", Service: ServiceEndpoint{"udp", "127.0.0.1", goodEcho.LocalAddr().(*net.UDPAddr).Port}},
			}
			b.Config.Consume = []Consume{{ID: "bad", Expose: HostPort{"127.0.0.1", unusedUDPPort(t)}}, {ID: "good", Expose: HostPort{"127.0.0.1", unusedUDPPort(t)}}}
			if err := provider.Start(a); err != nil {
				t.Fatal(err)
			}
			if err := consumer.Start(b); err != nil {
				t.Fatal(err)
			}
			channels := 2
			if stage == "open" {
				channels = 1
			}
			ready := func(s Snapshot) bool {
				return len(s.PeerTransports) == 1 && s.PeerTransports[0].State == "active" && s.PeerTransports[0].ActiveChannels == channels
			}
			waitSnapshot(t, provider, ready)
			before := waitSnapshot(t, consumer, ready).PeerTransports[0]
			dial := func(port int) net.Conn {
				conn, err := net.Dial("udp4", endpointString("127.0.0.1", port))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = conn.Close() })
				return conn
			}
			bad, good := dial(b.Config.Consume[0].Expose.Port), dial(b.Config.Consume[1].Expose.Port)
			if _, err := bad.Write([]byte("request")); err != nil {
				t.Fatal(err)
			}
			var diagnostics [2]Event
			for i, engine := range []*Engine{provider, consumer} {
				timer := time.NewTimer(3 * time.Second)
			find:
				for {
					select {
					case event := <-engine.Events():
						if event.Kind == "session" && event.MappingID == "bad" && event.Error != nil {
							diagnostics[i] = event
							break find
						}
					case <-timer.C:
						t.Fatalf("endpoint %d lost the UDP service error", i)
					}
				}
				timer.Stop()
				code, cause := "service_refused", "refused"
				if stage == "open" {
					code, cause = "service_unavailable", "fixture lookup failed"
				}
				diagnostic := diagnostics[i]
				if diagnostic.Error.Code != code || diagnostic.Stage != stage || diagnostic.Target != observer.target || diagnostic.SessionID == "" || diagnostic.Protocol != "udp" || !strings.Contains(diagnostic.Error.Message, cause) {
					t.Fatalf("endpoint %d lost diagnostic context: %+v", i, diagnostic)
				}
			}
			if diagnostics[0].SessionID != diagnostics[1].SessionID {
				t.Fatal("UDP error referred to different associations on each endpoint", diagnostics)
			}
			exchange := func(conn net.Conn, message string) {
				t.Helper()
				deadline := time.Now().Add(4 * time.Second)
				for time.Now().Before(deadline) {
					_ = conn.SetDeadline(time.Now().Add(200 * time.Millisecond))
					_, _ = conn.Write([]byte(message))
					var data [128]byte
					if n, err := conn.Read(data[:]); err == nil && string(data[:n]) == message {
						return
					}
				}
				t.Fatal("UDP transfer failed", message)
			}
			exchange(good, "healthy")
			for _, engine := range []*Engine{provider, consumer} {
				for _, mapping := range engine.Snapshot().Mappings {
					if mapping.ID == "bad" && (mapping.Error == nil || !isSessionFault(mapping.Error)) {
						t.Fatal("snapshot hid the UDP service error", mapping)
					}
				}
			}
			observer.failing.Store(false)
			if stage == "read" {
				startEcho(badPort)
			}
			exchange(bad, "recovered")
			for _, engine := range []*Engine{provider, consumer} {
				waitSnapshotWithin(t, engine, time.Second, func(s Snapshot) bool {
					for _, mapping := range s.Mappings {
						if mapping.ID == "bad" {
							return mapping.Error == nil
						}
					}
					return false
				})
			}
			after := consumer.Snapshot().PeerTransports[0]
			if after.TransportID != before.TransportID || after.Generation != before.Generation || after.ActiveChannels != 2 {
				t.Fatal("a UDP service error disrupted the shared transport", before, after)
			}
		})
	}
}

func (p *failedServiceObserver) DialTCP(ctx context.Context, target string) (*net.TCPConn, error) {
	if target == p.target {
		select {
		case p.calls <- struct{}{}:
		default:
		}
	}
	return p.DefaultPlatform.DialTCP(ctx, target)
}

func TestFailedInitialServiceClosesOnlyItsSocketWithoutRetryLoop(t *testing.T) {
	server, _ := actualWorkerFixture(t)
	badPort := unusedTCPPort(t)
	badTarget := fmt.Sprintf("127.0.0.1:%d", badPort)
	observer := &failedServiceObserver{target: badTarget, calls: make(chan struct{}, 8)}
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, e := echo.Accept()
			if e != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	provider, consumer := NewEngine(Options{Platform: observer, RetryNetwork: true}), NewEngine(Options{RetryNetwork: true})
	defer provider.Close()
	defer consumer.Close()
	a, b := iceFixtureRequest(server, "alpha"), iceFixtureRequest(server, "beta")
	badExpose, goodExpose := unusedTCPPort(t), unusedTCPPort(t)
	a.Config.Provide = []Provide{{ID: "bad", Service: ServiceEndpoint{"tcp", "127.0.0.1", badPort}}, {ID: "good", Service: ServiceEndpoint{"tcp", "127.0.0.1", echo.Addr().(*net.TCPAddr).Port}}}
	b.Config.Consume = []Consume{{ID: "bad", Expose: HostPort{"127.0.0.1", badExpose}}, {ID: "good", Expose: HostPort{"127.0.0.1", goodExpose}}}
	if err = provider.Start(a); err != nil {
		t.Fatal(err)
	}
	if err = consumer.Start(b); err != nil {
		t.Fatal(err)
	}
	ready := func(s Snapshot) bool {
		return len(s.PeerTransports) == 1 && s.PeerTransports[0].State == "active" && s.PeerTransports[0].ActiveChannels == 2
	}
	waitSnapshot(t, provider, ready)
	waitSnapshot(t, consumer, ready)
	bad, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", badExpose), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer bad.Close()
	_ = bad.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = bad.Write([]byte("initial request"))
	_, err = bad.Read(make([]byte, 1))
	if err == nil {
		t.Fatal("failed service connection stayed open")
	}
	if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatal("initial failure waited for session retention timeout", err)
	}
	select {
	case <-observer.calls:
	case <-time.After(time.Second):
		t.Fatal("service was never dialed")
	}
	var diagnostic Event
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
find:
	for {
		select {
		case event := <-provider.Events():
			if event.Kind == "session" && event.MappingID == "bad" && event.Error != nil {
				diagnostic = event
				break find
			}
		case <-deadline.C:
			t.Fatal("missing service diagnostic")
		}
	}
	if diagnostic.Error.Code != "service_refused" || diagnostic.Target != badTarget || diagnostic.SessionID == "" || diagnostic.Stage != "dial" || !strings.Contains(diagnostic.Error.Message, "refused") {
		t.Fatalf("lost original cause: %+v", diagnostic)
	}
	good, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", goodExpose), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer good.Close()
	_ = good.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = good.Write([]byte("healthy"))
	reply := make([]byte, 7)
	if _, err = io.ReadFull(good, reply); err != nil || string(reply) != "healthy" {
		t.Fatalf("failed service disrupted healthy mapping: %q %v", reply, err)
	}
	select {
	case <-observer.calls:
		t.Fatal("failed initial socket retried in the background")
	case <-time.After(1200 * time.Millisecond):
	}
	state := provider.Snapshot()
	if !ready(state) {
		t.Fatal("application error closed shared transport", state)
	}
	for _, mapping := range state.Mappings {
		if mapping.ID == "bad" && (mapping.Error == nil || mapping.Error.Code != "service_refused") {
			t.Fatal("snapshot hid application error", mapping)
		}
	}
}
