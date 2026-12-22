package core

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sort"
	"sync"
	"time"
)

const pairCacheVersion = "pair-cache-v1"
const pairCacheLifetime = 180 * time.Second
const pairCacheReadyBudget = 3 * time.Second
const pairCacheConnectBudget = 2 * time.Second

type pairCacheNotice struct {
	Version   string `json:"version"`
	Owner     string `json:"owner"`
	PeerOwner string `json:"peer_owner"`
	Revision  string `json:"revision,omitempty"`
	EndAt     int64  `json:"end_at,omitempty"`
	ServerNow int64  `json:"server_now"`
	Sealed    []byte `json:"sealed,omitempty"`
	received  time.Time
}

type pairCacheSignal struct {
	Kind     string `json:"kind"`
	Revision string `json:"revision"`
	Owner    string `json:"owner"`
	Nonce    []byte `json:"nonce"`
}

type pairCacheSuccess struct {
	PeerOwner string `json:"peer_owner"`
	Sealed    []byte `json:"sealed"`
	Round     int    `json:"round,omitempty"`
	Trial     int    `json:"trial,omitempty"`
}

type pairCacheEnd struct {
	Revision string `json:"revision"`
	EndAt    int64  `json:"end_at"`
}

type pairCachePayload struct {
	Revision string
	Local    string
	Remote   string
	Observed string
	Network  []byte
	Round    int
	Trial    int
}

type localPairCache struct {
	notice   pairCacheNotice
	end      pairCacheEnd
	deadline time.Time
	rejected bool
}

// Engine owns these records, so an attempt or coordinator replacement cannot
// discard the local copy. Persistent recovery still uses the Worker's copy.
type pairCacheStore struct {
	mu      sync.Mutex
	entries map[string]*localPairCache
}

func pairOwner(id *natCacheIdentity) string {
	if id == nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(id.sign.Public().(ed25519.PublicKey))
}

func validPairOwner(owner string) bool {
	raw, err := base64.StdEncoding.DecodeString(owner)
	return err == nil && len(raw) == ed25519.PublicKeySize && base64.StdEncoding.EncodeToString(raw) == owner
}

func (n *pairCacheNotice) valid() bool {
	return n != nil && n.Version == pairCacheVersion && validPairOwner(n.Owner) && validPairOwner(n.PeerOwner) &&
		n.Owner != n.PeerOwner && n.ServerNow > 0 && n.EndAt >= 0 && n.EndAt <= n.ServerNow && len(n.Revision) <= 256 && len(n.Sealed) <= 8192
}

func (n *pairCacheNotice) deadline() time.Time {
	return n.received.Add(time.Duration(n.EndAt+pairCacheLifetime.Milliseconds()-n.ServerNow) * time.Millisecond)
}

func pairAAD(n *pairCacheNotice) []byte {
	data, _ := json.Marshal([]string{pairCacheVersion, n.Owner, n.PeerOwner, n.Revision})
	return data
}

func pairLocalKey(owner, peer string) string { return owner + "\n" + peer }

func (s *pairCacheStore) pruneLocked(now time.Time) {
	for key, entry := range s.entries {
		if entry.rejected || !entry.deadline.IsZero() && !now.Before(entry.deadline) {
			delete(s.entries, key)
		}
	}
}

func (s *pairCacheStore) put(n pairCacheNotice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(time.Now())
	if s.entries == nil {
		s.entries = make(map[string]*localPairCache)
	}
	key := pairLocalKey(n.Owner, n.PeerOwner)
	if entry := s.entries[key]; entry != nil && entry.notice.Revision == n.Revision {
		return
	}
	if s.entries[key] == nil {
		count := 0
		for _, entry := range s.entries {
			if entry.notice.Owner == n.Owner {
				count++
			}
		}
		for count >= 32 || len(s.entries) >= 128 {
			oldest := ""
			for candidate, entry := range s.entries {
				if entry.deadline.IsZero() || count >= 32 && entry.notice.Owner != n.Owner {
					continue
				}
				if oldest == "" || entry.deadline.Before(s.entries[oldest].deadline) {
					oldest = candidate
				}
			}
			if oldest == "" {
				return
			}
			if s.entries[oldest].notice.Owner == n.Owner {
				count--
			}
			delete(s.entries, oldest)
		}
	}
	n.Sealed = bytes.Clone(n.Sealed)
	s.entries[key] = &localPairCache{notice: n}
}

func (s *pairCacheStore) endLocked(entry *localPairCache, now time.Time) pairCacheEnd {
	if entry.end.EndAt == 0 {
		at := now.UnixMilli()
		if !entry.notice.received.IsZero() {
			at = entry.notice.ServerNow + now.Sub(entry.notice.received).Milliseconds()
		}
		entry.end = pairCacheEnd{entry.notice.Revision, at}
		entry.deadline = now.Add(pairCacheLifetime)
	}
	return entry.end
}

func (s *pairCacheStore) end(n *pairCacheNotice, revision string) *pairCacheEnd {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[pairLocalKey(n.Owner, n.PeerOwner)]
	if entry == nil || entry.notice.Revision != revision {
		return nil
	}
	ended := s.endLocked(entry, time.Now())
	return &ended
}

func (s *pairCacheStore) observe(n *pairCacheNotice) {
	if !n.valid() || n.EndAt <= 0 || n.received.IsZero() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.entries[pairLocalKey(n.Owner, n.PeerOwner)]
	if entry == nil || entry.notice.Revision != n.Revision {
		return
	}
	if entry.end.EndAt == 0 || n.EndAt < entry.end.EndAt {
		entry.end = pairCacheEnd{n.Revision, n.EndAt}
	}
	deadline := n.deadline()
	if entry.deadline.IsZero() || deadline.Before(entry.deadline) {
		entry.deadline = deadline
	}
	s.pruneLocked(time.Now())
}

func (s *pairCacheStore) ends(owner string) []pairCacheEnd {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(time.Now())
	var ends []pairCacheEnd
	for _, entry := range s.entries {
		if entry.notice.Owner == owner && entry.end.EndAt > 0 {
			ends = append(ends, entry.end)
		}
	}
	sort.Slice(ends, func(i, j int) bool { return ends[i].Revision < ends[j].Revision })
	return ends
}

func (s *pairCacheStore) restore(id *natCacheIdentity, n *pairCacheNotice, network []byte) (pairCachePayload, time.Time, error) {
	var payload pairCachePayload
	if !n.valid() || n.Owner != pairOwner(id) || id.pairSeal == nil || n.Revision == "" || n.EndAt <= 0 || n.received.IsZero() {
		return payload, time.Time{}, errors.New("pair cache is unavailable")
	}
	if n.ServerNow-n.EndAt >= pairCacheLifetime.Milliseconds() {
		return payload, time.Time{}, errors.New("pair cache expired")
	}
	sealed, deadline := n.Sealed, n.deadline()
	s.mu.Lock()
	if entry := s.entries[pairLocalKey(n.Owner, n.PeerOwner)]; entry != nil && entry.notice.Revision == n.Revision {
		if entry.rejected {
			s.mu.Unlock()
			return payload, deadline, errors.New("pair cache was rejected")
		}
		sealed = bytes.Clone(entry.notice.Sealed)
		if !entry.deadline.IsZero() && entry.deadline.Before(deadline) {
			deadline = entry.deadline
		}
	}
	s.mu.Unlock()
	if !time.Now().Before(deadline) {
		return payload, deadline, errors.New("pair cache expired")
	}
	data, err := id.pairSeal.Open(nil, nil, sealed, pairAAD(n))
	if err != nil {
		return payload, deadline, err
	}
	if json.Unmarshal(data, &payload) != nil || payload.Revision != n.Revision || len(network) == 0 || !bytes.Equal(payload.Network, network) {
		return payload, deadline, errors.New("pair cache network or revision changed")
	}
	if !payload.validEndpoints() {
		return payload, deadline, errors.New("pair cache endpoint is invalid")
	}
	return payload, deadline, nil
}

func (s *pairCacheStore) reject(n *pairCacheNotice) {
	if n == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.entries[pairLocalKey(n.Owner, n.PeerOwner)]; entry != nil && entry.notice.Revision == n.Revision {
		entry.rejected = true
	}
}

func (p *icePeer) preparePairData(a *iceAttempt, platform Platform, socket net.Addr, remote net.Addr, mux *muxPeer) {
	n := a.ready.PairCache
	if !n.valid() || n.Owner != pairOwner(p.coordinator.cacheIdentity.Load()) || mux.peerCacheOwner != n.PeerOwner {
		return
	}
	network, _ := cacheNetwork(a.ctx, platform, p.coordinator.request().Config.ICE)
	if len(network) == 0 {
		return
	}
	a.pairPayload = &pairCachePayload{Revision: fmt.Sprintf("%s/%d", a.ready.TransportID, a.ready.TransportGeneration),
		Local: natPunchLocalAddress(a.ctx, platform, socket, remote), Remote: remote.String(), Observed: mux.observedLocalAddress, Network: network}
	if !a.pairPayload.validEndpoints() {
		a.pairPayload = nil
	}
}

func (p *pairCachePayload) validEndpoints() bool {
	for _, raw := range []string{p.Local, p.Remote, p.Observed} {
		endpoint, err := netip.ParseAddrPort(raw)
		if err != nil || !endpoint.Addr().Is4() || endpoint.Addr().IsUnspecified() || endpoint.Addr().IsMulticast() || endpoint.Port() == 0 {
			return false
		}
	}
	return true
}

func (p *icePeer) persistPair(a *iceAttempt, live *liveICETransport) {
	if a.pairPayload == nil {
		return
	}
	c, n := p.coordinator, a.ready.PairCache
	id := c.cacheIdentity.Load()
	if c.pairs == nil || id == nil || id.pairSeal == nil || !n.valid() {
		return
	}
	copy := *n
	copy.Revision, copy.EndAt = a.pairPayload.Revision, 0
	data, _ := json.Marshal(a.pairPayload)
	copy.Sealed = id.pairSeal.Seal(nil, nil, data, pairAAD(&copy))
	c.pairs.put(copy)
	a.pairSuccess = &pairCacheSuccess{PeerOwner: copy.PeerOwner, Sealed: copy.Sealed, Round: a.pairPayload.Round, Trial: a.pairPayload.Trial}
	live.onPairEnd(func() {
		if ended := c.pairs.end(&copy, copy.Revision); ended != nil {
			message := signalMessage("pair_cache_end")
			message.TransportID, message.PairEnd = a.ready.TransportID, ended
			_ = c.send(message)
			if c.room != nil {
				c.room.publish()
			}
		}
	})
}

func (p *icePeer) reconnectPair(a *iceAttempt, platform Platform, cfg Config) (_ *liveICETransport, err error) {
	const round = 1
	c, n := p.coordinator, a.ready.PairCache
	diagnostic := NATPunchDiagnostic{Generation: a.ready.TransportGeneration, Round: round, Mode: "pair",
		StartedAt: time.Now().UTC().Format(time.RFC3339Nano), Dialer: a.ready.InitiatorID == c.deviceID()}
	defer func() {
		if err != nil {
			diagnostic.Error = redact(err.Error(), cfg)
		}
		diagnostic.ReadError = redact(diagnostic.ReadError, cfg)
		diagnostic.UDPReadError = redact(diagnostic.UDPReadError, cfg)
		a.process.diagnostic(diagnostic)
	}()
	step := func(stage, title string) {
		diagnostic.Stage = stage
		a.processStep(stage, title, round, 0)
	}
	step("pair_cache", "校验并恢复配对缓存")
	if c.pairs == nil || c.auth == nil {
		return nil, errors.New("pair cache requires authenticated coordination")
	}
	ctx, cancel := context.WithTimeout(a.ctx, pairCacheReadyBudget)
	defer cancel()
	network, _ := cacheNetwork(ctx, platform, cfg.ICE)
	payload, expires, err := c.pairs.restore(c.cacheIdentity.Load(), n, network)
	if err != nil {
		return nil, err
	}
	ctx, stopExpiry := context.WithDeadline(ctx, expires)
	defer stopExpiry()
	target, _ := netip.ParseAddrPort(payload.Remote)
	targets := []*net.UDPAddr{net.UDPAddrFromAddrPort(target)}
	diagnostic.TargetFirst, diagnostic.TargetLast = payload.Remote, payload.Remote
	a.process.targets(round, targets, diagnostic.Dialer)
	step("binding", "重新绑定缓存的 UDP 端口")
	pc, err := platform.ListenPacket(ctx, "udp4", payload.Local)
	if err != nil {
		return nil, fmt.Errorf("rebind cached socket: %w", err)
	}
	owned := false
	socketID := a.process.socket(pc, "business", round, 0)
	diagnostic.Sockets, diagnostic.LocalAddress = 1, pc.LocalAddr().String()
	attempt := newNATPunchAttempt([]net.PacketConn{pc})
	attempt.process = a.process
	closeSocket := func() {
		attempt.close()
		_ = pc.Close()
		a.process.record(NATPunchProcessEvent{Kind: "socket_closed", Title: "业务 socket 已关闭", SocketID: socketID, Round: round})
	}
	defer func() {
		if !owned {
			closeSocket()
		}
	}()
	nonce := make([]byte, 32)
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	message := signalMessage("pair_cache")
	message.TransportID, message.TransportGeneration, message.ToPeerID = a.ready.TransportID, a.ready.TransportGeneration, a.ready.PeerDevice
	message.Pair = &pairCacheSignal{Kind: "ready", Revision: n.Revision, Owner: n.Owner, Nonce: nonce}
	step("pair_ready", "交换配对缓存就绪信息并等待对端")
	if err = c.send(message); err != nil {
		return nil, err
	}
	var peerNonce []byte
	for len(peerNonce) == 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case err = <-a.failed:
			return nil, err
		case peer := <-a.events:
			if peer.Type != "pair_cache" || peer.Pair == nil {
				continue
			}
			if peer.Pair.Kind != "ready" || peer.Pair.Revision != n.Revision || peer.Pair.Owner != n.PeerOwner || len(peer.Pair.Nonce) != 32 {
				return nil, errors.New("peer pair cache differs")
			}
			peerNonce = peer.Pair.Nonce
		}
	}
	encode := func(value []byte) string {
		return pairCacheVersion + "/" + n.Revision + "/" + base64.StdEncoding.EncodeToString(value)
	}
	key, err := c.auth.punchKey(a.ready, encode(nonce), encode(peerNonce))
	if err != nil {
		return nil, err
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	// Peer readiness must not consume the UDP, QUIC and mux handshake budget.
	deadline := time.Now().Add(pairCacheConnectBudget)
	if expires.Before(deadline) {
		deadline = expires
	}
	ctx, stopConnect := context.WithDeadline(a.ctx, deadline)
	defer stopConnect()
	deadline, _ = ctx.Deadline()
	step("udp", "向缓存的对端地址发送 UDP 探测")
	attempt.diagnostic = diagnostic
	connection, err := attempt.run(ctx, diagnostic.Dialer, round, key, targets, p.punchTLS(a))
	diagnostic = attempt.diagnostic
	if diagnostic.QUICDialStarted {
		diagnostic.Stage = "quic"
	}
	if err != nil {
		return nil, err
	}
	step("mux", "QUIC 已建立，协商身份与业务通道")
	mux, err := newMuxPeerPrepared(a.ctx, p, connection, a.ready, nil, deadline)
	if err != nil {
		return nil, err
	}
	if mux.peerCacheOwner != n.PeerOwner {
		mux.close()
		return nil, errors.New("peer cache identity changed")
	}
	a.pairPayload = &pairCachePayload{Revision: fmt.Sprintf("%s/%d", a.ready.TransportID, a.ready.TransportGeneration),
		Local: pc.LocalAddr().String(), Remote: connection.RemoteAddr().String(), Observed: mux.observedLocalAddress, Network: network}
	if !a.pairPayload.validEndpoints() {
		a.pairPayload = nil
	}
	if mux.observedLocalAddress != "" {
		a.process.mapped(pc, mux.observedLocalAddress, "peer_observed", round, 0)
		diagnostic.MappedAddress = mux.observedLocalAddress
	}
	a.process.selected(pc, "", connection.RemoteAddr().String(), round)
	p.mu.Lock()
	p.stats.PathType = "direct"
	p.stats.LocalAddress, p.stats.RemoteAddress = mux.observedLocalAddress, connection.RemoteAddr().String()
	p.stats.LocalType, p.stats.RemoteType, p.stats.AddressFamily = "prflx", "prflx", "IPv4"
	p.mu.Unlock()
	live := &liveICETransport{ready: a.ready, pathType: "direct", mux: mux, quic: attempt.transports[0], session: connection, cancel: a.cancel}
	live.fixedCleanup = closeSocket
	owned = true
	step("connected", "配对缓存重连业务通道已就绪")
	return live, nil
}
