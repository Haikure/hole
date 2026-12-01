package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"hole/core"
	"hole/mobile"
)

func TestDesktopBoardNavigationAndServiceEditor(t *testing.T) {
	app := &desktopApp{preview: true, configText: previewConfig(), snapshot: previewSnapshot()}
	app.seedPreview()
	view := ui.NewTester(app.view, 1100, 760)
	click := func(name string) {
		t.Helper()
		if err := view.Click(name); err != nil {
			t.Fatal(err)
		}
		view.Advance(600 * time.Millisecond)
	}
	if !view.HasText("本机实时带宽") {
		t.Fatal("home must initially show local bandwidth")
	}
	click("设备节点 studio-laptop")
	if app.metricPeerID != "studio-laptop" || app.metricTransportID != "preview-laptop" || app.boardFocus != "" || !view.HasText("studio-laptop · 线路 RTT") {
		t.Fatal("device node did not select its own RTT without expanding the map")
	}
	click("本机节点")
	if app.metricPeerID != "" || !view.HasText("本机实时带宽") {
		t.Fatal("local node did not restore the bandwidth view")
	}
	click("设备连接")
	if app.boardFocus != "devices" || !view.HasText("本机候选") {
		t.Fatal("device cell did not open its live transport details")
	}
	click("设备节点 phone")
	if app.boardFocus != "" || app.metricPeerID != "phone" || app.metricPeer().RTTMS != 18 {
		t.Fatal("a compact device node did not return to the board with its own RTT")
	}
	click("设备连接")
	click("收起面板")
	if app.boardFocus != "" {
		t.Fatal("device cell did not collapse")
	}
	click("服务")
	click("添加服务")
	if !app.serviceOpen || !view.HasText("本机地址") {
		t.Fatal("service editor is not reachable from the top tabs")
	}
	app.reduceMotion = true
	click("设置")
	click("网络")
	if app.page != pageSettings || !view.HasText("ICE 与候选网络") {
		t.Fatal("network settings are not reachable with reduced motion")
	}
}

func TestConnectionControlStaysVisibleWhenPanelsExpand(t *testing.T) {
	for _, running := range []bool{false, true} {
		app := &desktopApp{preview: true, configText: previewConfig(), snapshot: previewSnapshot()}
		app.snapshot.RunRequested = running
		app.seedPreview()
		app.reduceMotion = true
		view := ui.NewTester(app.view, 900, 620)
		assertControl := func() {
			t.Helper()
			r, ok := view.Find("连接启停")
			if !ok || r.W < 80 || r.H < 30 || r.X < 0 || r.Y < 0 || r.X+r.W > 900 || r.Y+r.H > 64 {
				t.Fatalf("connection control is clipped: running=%v focus=%s bounds=%+v", running, app.boardFocus, r)
			}
		}
		assertControl()
		configuration, ok := view.Find("连接配置")
		boxes, _ := smallBoardBoxes(900)
		hero := boxes["hero"]
		if !ok || configuration.Y+configuration.H > 64+hero.H || configuration.X+configuration.W > hero.W {
			t.Fatalf("small-window configuration control is clipped: %+v", configuration)
		}
		for _, focus := range []string{"map", "devices", "voice"} {
			app.boardFocus = focus
			view.Frame()
			assertControl()
		}
		for _, page := range []int{pageSettings, pageServices, pageLogs} {
			app.page = page
			view.Frame()
			assertControl()
		}
	}
}

func TestPeerRelayRouteUsesReportedDeviceNode(t *testing.T) {
	peers := previewSnapshot().PeerTransports
	peer := peers[1]
	peer.PathType, peer.RelayDevice = "peer_relay", peers[0].PeerID
	r := ui.Rect{X: 100, Y: 60, W: 900, H: 500}
	start := ui.Point{X: r.X + r.W*.2, Y: r.Y + r.H*.51}
	end := ui.Point{X: r.X + r.W*.85, Y: r.Y + r.H*.53}
	hub, index := relayNode(peer, peers, r, start, end)
	expected := ui.Point{X: r.X + r.W*topologyPositions[0].X, Y: r.Y + r.H*topologyPositions[0].Y}
	if index != 0 || hub != expected {
		t.Fatalf("peer relay did not reuse the reported device node: index=%d hub=%+v", index, hub)
	}
	route := routeGeometry(start, end, &hub)
	if route.points[0] != start || route.points[routeSteps/2] != hub || route.points[routeSteps] != end {
		t.Fatal("peer relay route must pass through the actual relay before reaching its endpoint")
	}
	peer.RelayDevice = "outside-visible-nodes"
	if _, index := relayNode(peer, peers, r, start, end); index != -1 {
		t.Fatal("an unavailable relay was attributed to another device")
	}
	peer.PathType = "relay"
	peer.RelayDevice = peers[0].PeerID
	if _, index := relayNode(peer, peers, r, start, end); index != -1 {
		t.Fatal("a TURN path must not pass through a room device")
	}
}

func TestConfigFormAndServiceEditPreserveAdvancedOptions(t *testing.T) {
	text, err := updateConfig(previewConfig(), map[string]any{"ice.connectivity_timeout": "14s", "transport.allow_insecure_signal": true})
	if err != nil {
		t.Fatal(err)
	}
	app := &desktopApp{configText: text}
	app.loadForm()
	app.form.Name = "new-desktop"
	text, err = app.formConfig()
	if err != nil {
		t.Fatal(err)
	}
	text, err = editServiceConfig(text, serviceForm{OriginalID: "ssh", OriginalRole: "provide", ID: "shell", Role: "consume", Host: "::1", Port: "2222"}, false)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.ParseConfig([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DeviceName != "new-desktop" || !cfg.Transport.AllowInsecureSignal || time.Duration(cfg.ICE.ConnectivityTimeout) != 14*time.Second || len(cfg.Provide) != 1 || cfg.Provide[0].ID != "web-preview" || len(cfg.Consume) != 3 {
		t.Fatal("a visual edit changed unrelated shared-core options or services")
	}
	last := cfg.Consume[len(cfg.Consume)-1]
	if last.ID != "shell" || last.Expose.Addr != "::1" || last.Expose.Port != 2222 {
		t.Fatal("service role switch or IPv6 endpoint was not preserved")
	}
	if _, err := editServiceConfig(text, serviceForm{ID: "shell", Role: "consume", Host: "127.0.0.1", Port: "2222"}, false); err == nil {
		t.Fatal("duplicate service ID was accepted")
	}
}

func TestTrafficSamplesResetOnTransportGenerationChange(t *testing.T) {
	app := &desktopApp{}
	now := time.Unix(1_800_000_000, 0)
	snapshot := core.Snapshot{PeerTransports: []core.PeerTransportSnapshot{{PeerID: "peer", TransportID: "transport", Generation: 1, BytesSent: 1000, BytesReceived: 2000}}}
	app.recordSnapshot(snapshot, now)
	snapshot.PeerTransports[0].BytesSent += 2048
	snapshot.PeerTransports[0].BytesReceived += 4096
	app.recordSnapshot(snapshot, now.Add(time.Second))
	if app.latestRate().Sent != 2048 || app.latestRate().Received != 4096 {
		t.Fatal("traffic counters were not sampled as bytes per second")
	}
	if app.peerRates[transportKey(snapshot.PeerTransports[0])] != app.latestRate() {
		t.Fatal("path animation did not receive the current transport's directional rates")
	}
	snapshot.PeerTransports[0].Generation = 2
	snapshot.PeerTransports[0].BytesSent = 10
	snapshot.PeerTransports[0].BytesReceived = 20
	app.recordSnapshot(snapshot, now.Add(2*time.Second))
	if app.latestRate() != (trafficSample{}) {
		t.Fatal("reconnected transport produced a false traffic spike")
	}
	if len(app.peerRates) != 1 || app.peerRates[transportKey(snapshot.PeerTransports[0])] != (trafficSample{}) {
		t.Fatal("reconnected transport retained the previous path's activity")
	}
}

func TestLatencyColorBands(t *testing.T) {
	for _, test := range []struct {
		rtt  int64
		band latencyBand
	}{{0, latencyUnknown}, {-1, latencyUnknown}, {1, latencyLow}, {99, latencyLow}, {100, latencyLow}, {101, latencyMedium}, {199, latencyMedium}, {200, latencyHigh}} {
		if got := latencyBandFor(test.rtt); got != test.band {
			t.Errorf("latencyBandFor(%d) = %d, want %d", test.rtt, got, test.band)
		}
	}
}

func TestConnectionPendingStates(t *testing.T) {
	for _, test := range []struct {
		snapshot core.Snapshot
		want     bool
	}{
		{core.Snapshot{RunRequested: true, EngineState: "starting"}, true},
		{core.Snapshot{RunRequested: true, EngineState: "running", SignalState: "joining"}, true},
		{core.Snapshot{RunRequested: true, EngineState: "running", SignalState: "reconnecting"}, true},
		{core.Snapshot{RunRequested: true, EngineState: "running", SignalState: "joined"}, false},
		{core.Snapshot{EngineState: "stopped", SignalState: "joining"}, false},
	} {
		if got := connectionPending(test.snapshot); got != test.want {
			t.Errorf("connectionPending(%+v) = %v, want %v", test.snapshot, got, test.want)
		}
	}
}

func TestStartRequestPassesServiceConfigToSharedEngine(t *testing.T) {
	request, err := startRequest(`server:
  url: wss://example.invalid/ws
  password: PRIVATE_SIGNAL
room:
  name: desktop-test
  password: PRIVATE_ROOM
device_name: desktop-test
provide:
  - id: ssh
    service: tcp://[::1]:22
consume:
  - id: web
    expose: '[::1]:8080'
`)
	if err != nil {
		t.Fatal(err)
	}

	engine := mobile.NewEngine(nil)
	defer engine.Close()
	if err := engine.ApplyConfig(request); err != nil {
		t.Fatalf("shared engine rejected GUI request: %v", err)
	}
	if strings.Contains(engine.SnapshotJSON(), "PRIVATE_") {
		t.Fatal("runtime snapshot exposed a credential")
	}
}

func TestAndroidBackupConversionPreservesCoreSettingsAndCredentials(t *testing.T) {
	text := `{"format":"hole-android-backup","version":2,"password":"signal-secret","token":"room-secret","turnCredential":"turn-secret","config":{"schemaVersion":2,"voice":{"enabled":true,"group":"team"},"connection":{"serverUrl":"wss://example.invalid/ws","room":"room-a","deviceName":"android","sessionTimeout":"12m","candidateInterfaces":["wlan0"],"ice":{"port_mapping":"off","stun_urls":["stun:example.invalid:3478"]},"turn":{"mode":"manual","ttl":"2h","urls":["turn:example.invalid:3478"],"username":"alice","order":["udp"]},"relay":{"order":["udp"]}},"provide":[{"id":"ssh","protocol":"tcp","host":"::1","port":22,"enabled":true}],"consume":[{"id":"web","host":"127.0.0.1","port":8080,"enabled":true}]}}`

	configText, err := androidBackupToConfig(text)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.ParseConfig([]byte(configText))
	if err != nil {
		t.Fatalf("converted Android backup is invalid: %v\n%s", err, configText)
	}
	if cfg.ServerURL != "wss://example.invalid/ws" || cfg.Password != "signal-secret" || cfg.Token != "room-secret" || cfg.TURN.Credential != "turn-secret" {
		t.Fatalf("credentials or endpoint were not preserved: %#v", cfg)
	}
	if !cfg.Voice.Enabled || cfg.Voice.Group != "team" || cfg.SessionTimeout.String() != "12m0s" || cfg.ICE.PortMapping != "off" || len(cfg.Provide) != 1 || cfg.Provide[0].Service.Addr != "::1" || len(cfg.Consume) != 1 {
		t.Fatalf("backup settings were not preserved: %#v", cfg)
	}
}

func TestLegacyDesktopBackupConversionKeepsSecretsAndService(t *testing.T) {
	text := `{"format":"hole-desktop-backup","version":1,"config":{"schema_version":1,"connection":{"serverUrl":"wss://example.invalid/ws","room":"legacy-room","deviceName":"legacy-desktop","sessionTimeout":"10m","candidateInterfaces":[],"candidateAddresses":[],"allowInsecureSignal":false,"ice":{"port_mapping":"auto","stun_urls":["stun:example.invalid:3478"]},"turn":{"mode":"worker","ttl":"6h","urls":[],"username":"","order":[]},"relay":{"device":"","order":[],"serve":{"enabled":false,"maxPairs":0,"bandwidthMbps":0}}},"voice":{"enabled":false},"provide":[{"id":"ssh","protocol":"tcp","host":"127.0.0.1","port":22,"enabled":true}],"consume":[]},"secrets":{"password":"legacy-signal","token":"legacy-room-secret","turn_credential":""}}`
	configText, err := legacyDesktopBackupToConfig(text)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := core.ParseConfig([]byte(configText))
	if err != nil {
		t.Fatalf("converted desktop backup is invalid: %v\n%s", err, configText)
	}
	if cfg.ServerURL != "wss://example.invalid/ws" || cfg.Password != "legacy-signal" || cfg.Token != "legacy-room-secret" || len(cfg.Provide) != 1 || cfg.Provide[0].ID != "ssh" {
		t.Fatalf("legacy backup values were not preserved: %#v", cfg)
	}
}

func TestPreferencesPersistMotionThemeAndResumeChoice(t *testing.T) {
	path := filepath.Join(t.TempDir(), "preferences.json")
	app := &desktopApp{prefsPath: path, themeID: "nord", dark: true, reduceMotion: true, resumeOnOpen: true, resumeRequest: true,
		audioInput: voiceAudioDevice{ID: "capture-id", Name: "USB 麦克风"}, audioOutput: voiceAudioDevice{ID: "playback-id", Name: "USB 耳机"}}
	app.savePreferences()

	loaded := &desktopApp{prefsPath: path}
	loaded.loadPreferences()
	if loaded.themeID != "nord" || !loaded.dark || !loaded.reduceMotion || !loaded.resumeOnOpen || !loaded.resumeRequest {
		t.Fatalf("preferences did not persist: %#v", loaded)
	}
	if loaded.audioInput != app.audioInput || loaded.audioOutput != app.audioOutput {
		t.Fatalf("audio device choices did not persist: input=%+v output=%+v", loaded.audioInput, loaded.audioOutput)
	}
}

func TestVoiceDeviceSelectionKeepsInputAndOutputIndependent(t *testing.T) {
	app := &desktopApp{preview: true, reduceMotion: true, snapshot: previewSnapshot(), boardFocus: "voice", audioDesired: true, audioDevicesLoaded: true,
		audioInputs:  []voiceAudioDevice{{ID: "input-1", Name: "USB 麦克风"}, {ID: "input-2", Name: "USB 麦克风"}},
		audioOutputs: []voiceAudioDevice{{ID: "output-1", Name: "USB 耳机"}, {ID: "output-2", Name: "USB 耳机"}}}
	view := ui.NewTester(app.view, 900, 620)
	click := func(name string) {
		t.Helper()
		if err := view.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	click("语音输入设备")
	click("USB 麦克风（2）")
	if app.audioInput.ID != "input-2" || app.audioOutput.ID != "" {
		t.Fatalf("input selection changed the output: input=%+v output=%+v", app.audioInput, app.audioOutput)
	}
	click("语音输出设备")
	click("USB 耳机（2）")
	if app.audioInput.ID != "input-2" || app.audioOutput.ID != "output-2" {
		t.Fatalf("output selection changed the input: input=%+v output=%+v", app.audioInput, app.audioOutput)
	}
	app.audioInputs = nil
	view.Frame()
	if !view.HasText("USB 麦克风（未连接）") {
		t.Fatal("a disconnected device must retain its choice and show that it is unavailable")
	}
	click("语音输入设备")
	click("跟随系统默认")
	if app.audioInput.ID != "" || app.audioOutput.ID != "output-2" || app.currentAudio() != nil {
		t.Fatal("restoring the default input must preserve the output and keep preview audio closed")
	}
}

func TestStartRequestRejectsUnsupportedDesktopModes(t *testing.T) {
	base := "server:\n  url: wss://example.invalid/ws\n  password: signal\nroom:\n  name: test\n  password: room\ndevice_name: desktop-test\n"
	tests := []struct {
		name string
		cfg  string
		want string
	}{
		{
			name: "fixed endpoint",
			cfg:  base + "transport:\n  fixed_endpoint:\n    listen: 0.0.0.0:40000\n    advertise: gateway.example.com:50000\n",
			want: "固定入口直连",
		},
		{
			name: "relay server",
			cfg:  base + "transport:\n  fixed_endpoint:\n    listen: 0.0.0.0:40000\n    advertise: gateway.example.com:50000\nrelay:\n  serve:\n    enabled: true\n",
			want: "中继服务器模式",
		},
		{
			name: "Minecraft discovery",
			cfg:  base + "provide:\n  - id: game\n    service: tcp://127.0.0.1:25565\n    discovery: minecraft\n    minecraft:\n      version: 1.20.1\n",
			want: "Minecraft 配置",
		},
		{
			name: "Minecraft voice forwarding",
			cfg:  base + "voice:\n  enabled: true\n  group: " + strings.Repeat("a", 64) + "\n  server: desktop-test\n  forward_only: true\n",
			want: "Minecraft 语音转发",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := startRequest(tt.cfg); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("startRequest() error = %v, want message containing %q", err, tt.want)
			}
		})
	}
}
