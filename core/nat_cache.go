package core

import (
	"context"
	"encoding/json"
	"net"
	"net/netip"
	"slices"
	"time"

	"hole/core/natprobe"
)

const maxCacheExits = 24
const maxNATCacheTTLSeconds = int(natprobe.MaxCacheLifetime / time.Second)

var sharedAddressSpace = netip.MustParsePrefix("100.64.0.0/10")

type natExit struct{ local, ip string }

type punchCache struct {
	id       *natCacheIdentity
	notice   *natCacheNotice
	network  []byte
	runtime  string
	epoch    uint64
	exits    []string
	rejected bool
}

type cachedModel struct {
	Runtime string
	Model   NATSnapshot
	Single  natprobe.IPEvidence
}

func (n *natCacheNotice) enabled() bool {
	return n != nil && n.TTL > 0 && n.TTL <= maxNATCacheTTLSeconds
}

func (m iceSignalMessage) cacheEnabled() bool {
	return m.NATCache.enabled() && m.DirectStage == "punch" && m.Phase == "direct" &&
		m.PunchModelReuse && m.PunchStart == natPunchStart && m.PunchSchedule == natPunchSchedule &&
		m.PunchCalibration == natPunchCalibration && !m.RelayRequired && !m.RoomControl &&
		softwareVersionAtLeast(CoreVersion, natCacheMinimum) && softwareVersionAtLeast(m.WorkerVersion, natCacheMinimum) &&
		softwareVersionAtLeast(m.PeerCoreVersion, natCacheMinimum)
}

// Select the same IPv4 route as the prediction sockets. UDP connect only asks
// the kernel for a source address, without sending a probe.
func cacheNetwork(ctx context.Context, platform Platform, cfg ICEConfig) ([]byte, string) {
	source, ok := platform.(ICEPlatform)
	if !ok {
		return nil, ""
	}
	var gateway, transport string
	if provider, ok := platform.(GatewayPlatform); ok {
		if addr, err := provider.DefaultGateway(ctx); err == nil && addr.Is4() {
			gateway = addr.String()
		}
	}
	if provider, ok := platform.(interface{ NATNetworkSnapshot() NetworkSnapshot }); ok {
		transport = provider.NATNetworkSnapshot().Transport
	}
	facts, err := source.InterfaceSnapshots(ctx)
	if err != nil {
		return nil, ""
	}
	type routeAddress struct{ name, ip string }
	var candidates []routeAddress
	for _, f := range facts {
		if !f.Up || f.Loopback || f.Name == "" {
			continue
		}
		for _, raw := range f.Addresses {
			if ip, err := netip.ParseAddr(raw); err == nil && ip.Is4() && ip.IsGlobalUnicast() {
				candidates = append(candidates, routeAddress{name: f.Name, ip: ip.String()})
			}
		}
	}
	if len(candidates) == 0 {
		return nil, ""
	}
	local := candidates[0].ip
	if len(cfg.InterfaceAllowlist) > 0 {
		bind, err := natPunchBind(ctx, platform, cfg)
		if err != nil {
			return nil, ""
		}
		local, _, _ = net.SplitHostPort(bind)
	} else if len(candidates) > 1 {
		conn, err := platform.DialUDP(ctx, net.UDPAddrFromAddrPort(netip.MustParseAddrPort("192.0.2.1:3478")))
		if err != nil {
			return nil, ""
		}
		local, _, _ = net.SplitHostPort(conn.LocalAddr().String())
		conn.Close()
	}
	for _, route := range candidates {
		if route.ip == local {
			data, _ := json.Marshal([]any{natCacheVersion, transport, route.name, local, gateway, cfg.InterfaceAllowlist, natURLs(cfg)})
			return data, local
		}
	}
	return nil, ""
}

func publicExit(raw string) bool {
	ip, err := netip.ParseAddr(raw)
	return err == nil && ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() &&
		!sharedAddressSpace.Contains(ip) && ip.As4()[0] != 0 && ip.As4()[0] < 224
}

func (p *icePeer) punchCache(a *iceAttempt, platform Platform, cfg ICEConfig) *punchCache {
	if !a.ready.cacheEnabled() {
		return nil
	}
	c := p.coordinator
	key, local := cacheNetwork(a.ctx, platform, cfg)
	cache := &punchCache{id: c.cacheIdentity.Load(), notice: a.ready.NATCache, network: key, runtime: c.runtimeID, epoch: a.networkEpoch}
	c.natMu.Lock()
	cache.rejected = cache.notice.Revision != "" && c.rejectedCacheRevision == cache.notice.Revision
	c.natMu.Unlock()
	for _, exit := range a.stunExits {
		if exit.local != "" && exit.local != "0.0.0.0" && exit.local != local {
			continue
		}
		cache.rememberExit(exit.ip)
	}
	return cache
}

func (c *punchCache) rememberExit(ip string) {
	if publicExit(ip) && !slices.Contains(c.exits, ip) {
		if len(c.exits) == maxCacheExits {
			c.exits = c.exits[1:]
		}
		c.exits = append(c.exits, ip)
	}
}

func (p *icePeer) rejectCache(a *iceAttempt) {
	if a.cache != nil && a.cache.notice.Revision != "" {
		c := p.coordinator
		c.natMu.Lock()
		c.rejectedCacheRevision = a.cache.notice.Revision
		c.natMu.Unlock()
	}
}

func (c *punchCache) accepts(m NATSnapshot) bool {
	if m.CacheUntil == 0 {
		return true
	}
	t, err := time.Parse(time.RFC3339Nano, m.ProbedAt)
	return c != nil && err == nil && m.CacheUntil > t.UnixMilli() && m.CacheUntil <= t.UnixMilli()+int64(c.notice.TTL)*1000
}

func (c *punchCache) restore() (NATSnapshot, bool) {
	if c == nil || c.rejected || c.id == nil || len(c.network) == 0 || len(c.notice.Sealed) == 0 || len(c.notice.Sealed) > 8192 ||
		c.notice.ExpiresAt <= time.Now().UnixMilli() {
		return NATSnapshot{}, false
	}
	data, err := c.id.seal.Open(nil, nil, c.notice.Sealed, c.network)
	var saved cachedModel
	if err != nil || json.Unmarshal(data, &saved) != nil {
		return NATSnapshot{}, false
	}
	m := saved.Model
	t, err := time.Parse(time.RFC3339Nano, m.ProbedAt)
	if err != nil || m.CacheUntil == 0 || m.LastMappingPort != 0 {
		return NATSnapshot{}, false
	}
	m.CacheUntil = min(m.CacheUntil, c.notice.ExpiresAt, t.UnixMilli()+int64(c.notice.TTL)*1000)
	if natGroup(m) == "unknown" {
		return NATSnapshot{}, false
	}
	m.SingleExit = saved.Single
	continuous := c.runtime != "" && saved.Runtime == c.runtime && m.Epoch == c.epoch
	if !continuous && !slices.ContainsFunc(c.exits, func(ip string) bool {
		return m.PublicIP == ip || m.SingleExit.IP == ip || slices.ContainsFunc(m.IPEvidence, func(e natprobe.IPEvidence) bool { return e.IP == ip })
	}) {
		return NATSnapshot{}, false
	}
	m.Epoch = c.epoch
	c.mergeICE(&m)
	return m, true
}

func (c *punchCache) success(m NATSnapshot, round, trial int) *natPunchSuccess {
	if c == nil {
		return nil
	}
	win := &natPunchSuccess{Round: round, Trial: trial, Revision: c.notice.Revision}
	t, err := time.Parse(time.RFC3339Nano, m.ProbedAt)
	if c.id == nil || len(c.network) == 0 || err != nil || m.Epoch != c.epoch || natGroup(m) == "unknown" {
		return win
	}
	if m.CacheUntil == 0 {
		m.CacheUntil = t.UnixMilli() + int64(c.notice.TTL)*1000
	}
	if m.CacheUntil <= time.Now().UnixMilli() {
		return win
	}
	m.Network, m.LastMappingPort, m.FilteringServer, m.Reason = "", 0, "", ""
	body, err := json.Marshal(cachedModel{c.runtime, m, m.SingleExit})
	if err == nil && len(body)+c.id.seal.Overhead() <= 8192 {
		win.Sealed = c.id.seal.Seal(nil, nil, body, c.network)
	}
	return win
}

func (c *punchCache) mergeICE(m *NATSnapshot) {
	if c == nil || m.Status != "complete" {
		return
	}
	if m.PublicIP == "" && len(m.IPEvidence) == 0 && publicExit(m.SingleExit.IP) {
		m.PublicIP = m.SingleExit.IP
	}
	for _, ip := range c.exits {
		observeExit(m, ip)
	}
}

func observeCalibration(m *NATSnapshot, plan *natPunchPlan) {
	if plan == nil {
		return
	}
	// A retained cone may rotate while the other side calibrates again.
	// Fixed-step strategies must keep their original IP until a refresh.
	if natGroup(*m) == "cone" || len(m.IPEvidence) >= 2 {
		observeExit(m, plan.IP)
	}
}

// Never infer a trend from ports allocated to unrelated sockets. Keep the
// original evidence per exit and move freshly observed exits to the front.
func observeExit(m *NATSnapshot, ip string) {
	if !publicExit(ip) {
		return
	}
	entries := slices.Clone(m.IPEvidence)
	if len(entries) == 0 {
		first := m.SingleExit
		if first.IP == "" && m.PublicIP != "" {
			first = natprobe.IPEvidence{IP: m.PublicIP, Targets: 1, Ports: 1, Trend: "unknown"}
		}
		if !publicExit(first.IP) || first.IP == ip {
			return
		}
		entries = append(entries, first)
	}
	e := natprobe.IPEvidence{IP: ip, Targets: 1, Ports: 1, Trend: "unknown"}
	for i, old := range entries {
		if old.IP == ip {
			e = old
			entries = slices.Delete(entries, i, i+1)
			break
		}
	}
	m.IPEvidence = append([]natprobe.IPEvidence{e}, entries[:min(len(entries), maxCacheExits-1)]...)
	m.PublicIP, m.SingleExit = "", natprobe.IPEvidence{}
}
