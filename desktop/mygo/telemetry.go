package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"hole/core"
)

type trafficSample struct{ Sent, Received float64 }
type peerCounters struct{ Sent, Received uint64 }

func transportKey(p core.PeerTransportSnapshot) string {
	return fmt.Sprintf("%s/%s/%d", p.PeerID, p.TransportID, p.Generation)
}

func (a *desktopApp) OnEvent(raw string) {
	var e core.Event
	if json.Unmarshal([]byte(raw), &e) != nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.pendingEvents) == 256 {
		copy(a.pendingEvents, a.pendingEvents[1:])
		a.pendingEvents = a.pendingEvents[:255]
	}
	a.pendingEvents = append(a.pendingEvents, e)
}

// Called under a.mu, on the UI thread. Samples are rates from matching
// transport generations, so a reconnect cannot turn a counter reset into a spike.
func (a *desktopApp) recordSnapshot(s core.Snapshot, now time.Time) {
	a.events = append(a.events, a.pendingEvents...)
	a.pendingEvents = nil
	if len(a.events) > 200 {
		a.events = append([]core.Event(nil), a.events[len(a.events)-200:]...)
	}
	if !a.sampleTime.IsZero() && now.Sub(a.sampleTime) < 500*time.Millisecond {
		return
	}
	next := make(map[string]peerCounters, len(s.PeerTransports))
	nextRates := make(map[string]trafficSample, len(s.PeerTransports))
	peerRates := make(map[string]trafficSample, len(s.PeerTransports))
	var sample trafficSample
	nextLatencies := make(map[string][]int64, len(s.PeerTransports))
	for _, p := range s.PeerTransports {
		key := transportKey(p)
		counters := peerCounters{p.BytesSent, p.BytesReceived}
		next[key] = counters
		var rate trafficSample
		if previous, ok := a.previousPeers[key]; ok && !a.sampleTime.IsZero() {
			seconds := now.Sub(a.sampleTime).Seconds()
			if p.BytesSent >= previous.Sent {
				rate.Sent = float64(p.BytesSent-previous.Sent) / seconds
			}
			if p.BytesReceived >= previous.Received {
				rate.Received = float64(p.BytesReceived-previous.Received) / seconds
			}
		}
		nextRates[key] = rate
		sample.Sent += rate.Sent
		sample.Received += rate.Received
		total := peerRates[p.PeerID]
		total.Sent += rate.Sent
		total.Received += rate.Received
		peerRates[p.PeerID] = total
		if p.RTTMS > 0 {
			history := append(a.peerLatencies[key], p.RTTMS)
			if len(history) > 20 {
				history = append([]int64(nil), history[len(history)-20:]...)
			}
			nextLatencies[key] = history
		}
	}
	a.peerLatencies = nextLatencies
	a.peerRates = nextRates
	if !a.sampleTime.IsZero() {
		a.history = append(a.history, trafficFrame{Start: a.sampleTime, End: now, Total: sample, Peers: peerRates})
	}
	a.previousPeers, a.sampleTime = next, now
	// Retain one extra miniature-chart bucket so its oldest completed column
	// remains intact until the whole column scrolls out of view.
	cutoff := now.Add(-trafficWindow - 9*time.Second)
	first := 0
	for first < len(a.history) && !a.history[first].End.After(cutoff) {
		first++
	}
	if first > 0 {
		a.history = append([]trafficFrame(nil), a.history[first:]...)
	}
}

func (a *desktopApp) latestRate() trafficSample {
	if len(a.history) == 0 {
		return trafficSample{}
	}
	return a.history[len(a.history)-1].Total
}

func (a *desktopApp) metricPeer() *core.PeerTransportSnapshot {
	if a.metricPeerID == "" {
		return nil
	}
	for i := range a.snapshot.PeerTransports {
		if a.snapshot.PeerTransports[i].PeerID == a.metricPeerID && (a.metricTransportID == "" || a.snapshot.PeerTransports[i].TransportID == a.metricTransportID) {
			return &a.snapshot.PeerTransports[i]
		}
	}
	return nil
}

type latencyBand uint8

const (
	latencyUnknown latencyBand = iota
	latencyLow
	latencyMedium
	latencyHigh
)

func latencyBandFor(rtt int64) latencyBand {
	switch {
	case rtt <= 0:
		return latencyUnknown
	case rtt <= 100:
		return latencyLow
	case rtt < 200:
		return latencyMedium
	default:
		return latencyHigh
	}
}

func bandwidthValue(bytesPerSecond float64) (string, string) {
	bits := bytesPerSecond * 8
	if bits >= 1_000_000_000 {
		return fmt.Sprintf("%.2f", bits/1_000_000_000), "Gbps"
	}
	if bits > 0 && bits < 1_000_000 {
		return fmt.Sprintf("%.0f", bits/1000), "Kbps"
	}
	return fmt.Sprintf("%.1f", bits/1_000_000), "Mbps"
}

func eventClock(value string) string {
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.Local().Format("15:04:05")
	}
	return valueOr(value, "—")
}

func eventTitle(e core.Event) string {
	if e.Error != nil {
		return e.Error.Message
	}
	if e.Message != "" {
		return e.Message
	}
	switch e.Kind {
	case "engine", "engine_state":
		return "核心状态 · " + valueOr(e.State, "已更新")
	case "signal", "signal_state":
		return "信令 · " + signalLabel(e.State)
	case "mapping", "mapping_state":
		return e.MappingID + " · " + mappingState(e.State)
	case "transport", "peer_transport", "transport_state":
		return e.Peer + " · " + pathLabel(e.Path) + " · " + valueOr(e.State, e.Phase)
	case "nat_diagnostic":
		return "NAT 检测 · " + valueOr(e.State, e.Phase)
	case "voice_state":
		return "房间语音 · " + voiceStatus(e.VoiceState)
	case "session":
		return fmt.Sprintf("%s · %s 会话 · %s", e.MappingID, strings.ToUpper(e.Protocol), e.State)
	case "listener":
		return fmt.Sprintf("%s · 本机监听 · %s", e.MappingID, valueOr(e.Target, e.State))
	case "config":
		return "配置 · " + valueOr(map[string]string{"applying": "正在应用", "applied": "已应用", "unchanged": "未改变", "staged": "已就绪"}[e.State], e.State)
	case "room":
		return "房间成员与服务已更新"
	case "network":
		return "网络 · " + valueOr(map[string]string{"changed": "已切换", "recovering": "正在恢复"}[e.State], e.State)
	case "turn":
		return "TURN 凭据 · " + valueOr(map[string]string{"ready": "已就绪", "requesting": "正在获取", "pending": "等待重试", "unavailable": "暂不可用"}[e.State], e.State)
	default:
		return strings.TrimSpace(e.Kind + " · " + valueOr(e.State, e.Phase))
	}
}

func previewConfig() string {
	return "server:\n  url: wss://signal.example.net/ws\n  password: preview-signal\nroom:\n  name: studio\n  password: preview-room\ndevice_name: studio-desktop\nsession_timeout: 10m\nice:\n  port_mapping: auto\n  stun_urls:\n    - stun:stun.cloudflare.com:3478\nturn:\n  mode: worker\nvoice:\n  enabled: true\nprovide:\n  - id: ssh\n    service: tcp://127.0.0.1:22\n  - id: web-preview\n    service: tcp://127.0.0.1:5173\nconsume:\n  - id: media-stream\n    expose: 127.0.0.1:9000\n  - id: nas-files\n    expose: 127.0.0.1:8443\n"
}

func defaultConfig() string {
	return "server:\n  url: wss://HOST/ws\n  password: SIGNAL_PASSWORD\nroom:\n  name: ROOM\n  password: ROOM_PASSWORD\ndevice_name: desktop\nsession_timeout: 10m\nice:\n  port_mapping: auto\n  stun_urls:\n    - stun:stun.cloudflare.com:3478\nturn:\n  mode: worker\nvoice:\n  enabled: false\nprovide: []\nconsume: []\n"
}

func previewSnapshot() core.Snapshot {
	return core.Snapshot{Platform: core.DevicePlatformDesktop, Configured: true, RunRequested: true, EngineState: "running", SignalState: "joined", CoreVersion: core.CoreVersion,
		NATDiagnostic: previewNATDiagnostic(),
		Room:          &core.RoomSnapshot{GroupID: "studio", DiscoverySupported: true},
		Mappings: []core.MappingSnapshot{
			{ID: "ssh", Role: "provide", Protocol: "tcp", State: "active", Endpoint: "127.0.0.1:22", Peer: "studio-laptop", Path: "direct", TCPSessions: 3, ReadBytes: 14_000_000, WrittenBytes: 4_100_000},
			{ID: "web-preview", Role: "provide", Protocol: "tcp", State: "active", Endpoint: "127.0.0.1:5173", Peer: "studio-laptop", Path: "direct", TCPSessions: 5, ReadBytes: 38_200_000, WrittenBytes: 9_800_000},
			{ID: "media-stream", Role: "consume", Protocol: "udp", State: "active", Endpoint: "127.0.0.1:9000", Peer: "phone", Path: "direct", UDPSessions: 1, ReadBytes: 224_400_000, WrittenBytes: 6_800_000},
			{ID: "nas-files", Role: "consume", Protocol: "tcp", State: "active", Endpoint: "127.0.0.1:8443", Peer: "home-nas", Path: "relay", TCPSessions: 2, ReadBytes: 82_400_000, WrittenBytes: 31_000_000},
		},
		PeerTransports: []core.PeerTransportSnapshot{
			{PeerID: "studio-laptop", Platform: core.DevicePlatformDesktop, TransportID: "preview-laptop", Generation: 1, State: "active", PathType: "direct", RTTMS: 24, ActiveChannels: 8, BytesSent: 14_400_000, BytesReceived: 52_200_000, LocalCandidates: 6, RemoteCandidates: 4, LocalType: "host", LocalAddress: "192.168.1.20:48231", ObservedLocalAddress: "192.168.1.20:48231", RemoteAddress: "192.168.1.31:51240", AddressFamily: "IPv4", Profile: "quic"},
			{PeerID: "home-nas", Platform: core.DevicePlatformCLI, TransportID: "preview-nas", Generation: 1, State: "active", PathType: "relay", RTTMS: 58, ActiveChannels: 2, BytesSent: 31_000_000, BytesReceived: 82_400_000, LocalCandidates: 6, RemoteCandidates: 3, LocalType: "relay", LocalAddress: "203.0.113.20:49000", ObservedLocalAddress: "203.0.113.20:49000", LocalRelayProtocol: "udp", Profile: "quic"},
			{PeerID: "phone", Platform: core.DevicePlatformPhone, TransportID: "preview-phone", Generation: 1, State: "active", PathType: "direct", RTTMS: 18, ActiveChannels: 1, BytesSent: 6_800_000, BytesReceived: 224_400_000, LocalCandidates: 6, RemoteCandidates: 5, LocalType: "host", LocalAddress: "[2001:db8::20]:48231", ObservedLocalAddress: "[2001:db8::20]:48231", AddressFamily: "IPv6", Profile: "quic"},
		},
		Network: core.NetworkSnapshot{Transport: "Wi-Fi", Interface: "wlan0", Available: true, Validated: true, Addresses: []string{"192.168.1.20"}, NAT: core.NATSnapshot{Type: "restricted_cone"}},
		Voice: core.VoiceSnapshot{Enabled: true, State: "active", CaptureState: "active", Members: []core.VoiceMemberSnapshot{
			{DeviceName: "studio-desktop", Local: true, Voice: true, TransportState: "active", MediaState: "active"},
			{DeviceName: "studio-laptop", Voice: true, TransportState: "active", MediaState: "active"},
		}, CapturedFrames: 8400, MixedFrames: 8200},
	}
}

func (a *desktopApp) seedPreview() {
	now := time.Now().Truncate(time.Second)
	for i := 0; i < 90; i++ {
		x := float64(i)
		rate := trafficSample{Sent: 180_000 + 46_000*math.Sin(x*.35) + 22_000*math.Cos(x*.81), Received: 1_650_000 + 650_000*math.Sin(x*.065) + 210_000*math.Cos(x*.37)}
		peers := map[string]trafficSample{}
		for j, p := range a.snapshot.PeerTransports {
			peers[p.PeerID] = trafficSample{Sent: rate.Sent * []float64{.55, .35, .10}[j%3], Received: rate.Received * []float64{.38, .19, .43}[j%3]}
		}
		end := now.Add(time.Duration(i-89) * time.Second)
		a.history = append(a.history, trafficFrame{Start: end.Add(-time.Second), End: end, Total: rate, Peers: peers})
	}
	a.sampleTime = now
	a.peerLatencies = map[string][]int64{}
	a.peerRates = map[string]trafficSample{}
	rate := a.latestRate()
	for i, p := range a.snapshot.PeerTransports {
		key := transportKey(p)
		a.peerLatencies[key] = []int64{p.RTTMS + 4, p.RTTMS + 1, p.RTTMS + 2, p.RTTMS, p.RTTMS - 1, p.RTTMS + 1, p.RTTMS, p.RTTMS - 1, p.RTTMS + 1, p.RTTMS}
		a.peerRates[key] = trafficSample{Sent: rate.Sent * []float64{.55, .35, .10}[i%3], Received: rate.Received * []float64{.38, .19, .43}[i%3]}
	}
	nasPath := "home-nas · TURN / UDP 路径已建立"
	for _, peer := range a.snapshot.PeerTransports {
		if peer.PeerID == "home-nas" && peer.PathType == "peer_relay" {
			nasPath = "home-nas · 设备中继已建立 · 经 " + peer.RelayDevice
		}
	}
	for i, message := range []string{"已加入 studio 房间", "studio-laptop · ICE 直连已建立", "ssh · 本机服务已就绪", "web-preview · 本机服务已就绪", "phone · IPv6 直连已建立", nasPath, "房间语音已连接 · 2 位成员", "nas-files · 本地 8443 端口已就绪"} {
		a.events = append(a.events, core.Event{Kind: "state", Time: now.Add(time.Duration(i-8) * 7 * time.Second).Format(time.RFC3339), Message: message, State: "active"})
	}
}
