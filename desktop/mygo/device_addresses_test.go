package main

import (
	"reflect"
	"strings"
	"testing"

	"hole/core"
)

func TestDeviceIPsOnlyUseActivePeerObservations(t *testing.T) {
	s := core.Snapshot{RunRequested: true, Network: core.NetworkSnapshot{Addresses: []string{"192.168.9.9", "127.0.0.1"}}}
	for _, p := range []struct{ state, observed, kind string }{
		{"active", "203.0.113.8:5000", "host"},
		{"active", "[::ffff:203.0.113.8]:6000", "prflx"},
		{"switching", "[2001:db8::8]:5000", "host"},
		{"active", "192.168.1.8:5000", "fixed"},
		{"active", "198.51.100.4:5000", "relay"},
		{"connecting", "203.0.113.99:5000", "host"},
		{"paused", "203.0.113.99:5000", "host"},
		{"closed", "203.0.113.99:5000", "host"},
		{"active", "", "host"},
		{"active", "0.0.0.0:5000", "host"},
		{"active", "127.0.0.1:5000", "host"},
		{"active", "[::1]:5000", "host"},
		{"active", "[::ffff:127.0.0.1]:5000", "host"},
		{"active", "169.254.1.8:5000", "host"},
		{"active", "[fe80::8%eth0]:5000", "host"},
		{"active", "224.0.0.1:5000", "host"},
		{"active", "255.255.255.255:5000", "host"},
		{"active", "203.0.113.99:0", "host"},
		{"active", "example.com:5000", "host"},
	} {
		s.PeerTransports = append(s.PeerTransports, core.PeerTransportSnapshot{State: p.state, LocalType: p.kind, LocalAddress: "192.168.9.9:5555", ObservedLocalAddress: p.observed})
	}
	want := []string{"内网 IP · 192.168.1.8", "公网 IP · 203.0.113.8", "公网 IP · 2001:db8::8", "中继出口 IP · 198.51.100.4"}
	if got := deviceIPLines(s); !reflect.DeepEqual(got, want) {
		t.Fatalf("IP list = %q, want %q", got, want)
	}
	for i := range s.PeerTransports {
		s.PeerTransports[i].State = "closed"
	}
	if got := strings.Join(deviceIPLines(s), ""); got != "IP · 等待对端确认" {
		t.Fatalf("disconnected addresses remain visible: %s", got)
	}
	s.RunRequested = false
	if got := deviceIPLines(s); !reflect.DeepEqual(got, []string{"IP · 尚未连接"}) {
		t.Fatal(got)
	}
}
