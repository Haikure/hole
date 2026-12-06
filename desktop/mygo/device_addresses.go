package main

import (
	"net/netip"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

type deviceIP struct {
	address netip.Addr
	relay   bool
}

// Only active, peer-confirmed paths count. Interface lists, STUN probes and
// listeners describe possible addresses rather than the connections in use.
func deviceIPs(s core.Snapshot) []deviceIP {
	seen := map[deviceIP]bool{}
	var addresses []deviceIP
	for _, peer := range s.PeerTransports {
		if peer.State != "active" && peer.State != "switching" {
			continue
		}
		endpoint, err := netip.ParseAddrPort(peer.ObservedLocalAddress)
		if err != nil || endpoint.Port() == 0 {
			continue
		}
		ip := endpoint.Addr().Unmap()
		if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.Zone() != "" {
			continue
		}
		entry := deviceIP{address: ip, relay: peer.LocalType == "relay"}
		if !seen[entry] {
			seen[entry] = true
			addresses = append(addresses, entry)
		}
	}
	sort.Slice(addresses, func(i, j int) bool {
		if addresses[i].relay != addresses[j].relay {
			return !addresses[i].relay
		}
		return addresses[i].address.Less(addresses[j].address)
	})
	return addresses
}

func deviceIPLines(s core.Snapshot) []string {
	var lines []string
	for _, entry := range deviceIPs(s) {
		kind := "公网 IP"
		if entry.address.IsPrivate() {
			kind = "内网 IP"
		}
		if entry.relay {
			kind = "中继出口 IP"
		}
		lines = append(lines, kind+" · "+entry.address.String())
	}
	if len(lines) == 0 {
		status := "尚未连接"
		if s.RunRequested {
			status = "等待对端确认"
		}
		lines = []string{"IP · " + status}
	}
	return lines
}

func (a *desktopApp) deviceAddresses(c *ui.Context, compact bool) {
	lines := deviceIPLines(a.snapshot)
	if compact {
		ui.Text(c, strings.Join(lines, " / ")).FillWidth().FontSize(11).TextColor(muted(a.appearance())).SingleLine().Tooltip(strings.Join(lines, "\n"))
		return
	}
	// Keep the connection controls visible even with many IPv4/IPv6 paths.
	ui.Scroll(c).FillWidth().Height(float32(min(2, len(lines))) * 18).Shrink(0).Children(func() {
		ui.Column(c).FillWidth().Children(func() {
			for _, line := range lines {
				ui.Text(c, line).FillWidth().Height(18).FontSize(12).TextColor(muted(a.appearance())).SingleLine().Tooltip(line)
			}
		})
	})
}
