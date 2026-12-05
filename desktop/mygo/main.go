package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"gopkg.in/yaml.v3"
	"hole/core"
	"hole/mobile"
)

const (
	pageHome = iota
	pageServices
	pageDevices
	pageDiagnostics
	pageVoice
	pageSettings
	pagePunch
	pageLogs
)

type desktopApp struct {
	mu                sync.Mutex
	win               *mygo.Window
	tray              *mygo.Tray
	trayStatus        string
	engine            *mobile.Engine
	snapshot          core.Snapshot
	configText        string
	configCache       *configViewCache
	configError       string
	configNoticeKind  string
	configSaving      bool
	configNeedsSave   bool
	draftText         string
	draftBase         string
	draftLoaded       bool
	formInitial       connectionForm
	voiceError        string
	punchID           string
	punch             core.NATPunchProcess
	punchMotion       punchMotion
	punchRefreshAt    time.Time
	toast             string
	page              int
	dark              bool
	themeID           string
	reduceMotion      bool
	backupSecrets     bool
	resumeOnOpen      bool
	resumeRequest     bool
	configPath        string
	prefsPath         string
	audioOpMu         sync.Mutex
	audioMu           sync.Mutex
	audio             *voiceAudio
	audioMuted        bool
	audioDesired      bool
	busy              bool
	preview           bool
	boardFocus        string
	history           []trafficSample
	previousPeers     map[string]peerCounters
	sampleTime        time.Time
	peerLatencies     map[string][]int64
	peerRates         map[string]trafficSample
	routeAnimations   map[string]*routeAnimation
	metricPeerID      string
	metricTransportID string
	events            []core.Event
	pendingEvents     []core.Event
	eventsQuery       string
	settingsTab       int
	form              connectionForm
	formSource        string
	service           serviceForm
	serviceOpen       bool
	serviceError      string
	servicesQuery     string
	servicesRole      string
	confirmTitle      string
	confirmDetail     string
	confirmAction     func()
	confirmOpen       bool
	undoService       *serviceUndo

	audioInput          voiceAudioDevice
	audioOutput         voiceAudioDevice
	audioInputs         []voiceAudioDevice
	audioOutputs        []voiceAudioDevice
	audioDevicesLoaded  bool
	audioDevicesLoading bool
	audioDevicesError   string
}

func main() {
	preview := flag.Bool("preview", false, "show the UI with sample connection data")
	screenshot := flag.String("screenshot", "", "render a UI preview PNG and exit")
	screenshotPage := flag.String("screenshot-page", "home", "home, map, traffic, services, devices, diagnostics, voice, settings, appearance, punch or logs")
	screenshotDark := flag.Bool("screenshot-dark", false, "render the dark appearance")
	screenshotTheme := flag.String("screenshot-theme", "paper", "paper, nord, everforest or catppuccin")
	screenshotEmpty := flag.Bool("screenshot-empty", false, "render the unconfigured state")
	screenshotNode := flag.String("screenshot-node", "", "select a device node's RTT in the preview")
	screenshotPeerRelay := flag.Bool("screenshot-peer-relay", false, "preview a peer relay path through studio-laptop")
	screenshotPeers := flag.Int("screenshot-peers", 3, "number of sample device paths, from 3 to 16")
	screenshotWidth := flag.Int("screenshot-width", 1440, "width of the PNG preview")
	screenshotHeight := flag.Int("screenshot-height", 960, "height of the PNG preview")
	flag.Parse()

	app := &desktopApp{configPath: defaultConfigPath()}
	app.prefsPath = filepath.Join(filepath.Dir(app.configPath), "preferences.json")
	if *preview || *screenshot != "" {
		app.preview = true
		app.snapshot = previewSnapshot()
		for i := 3; i < min(16, *screenshotPeers); i++ {
			peer := app.snapshot.PeerTransports[0]
			peer.PeerID, peer.TransportID = fmt.Sprintf("device-%02d", i+1), fmt.Sprintf("preview-%02d", i+1)
			app.snapshot.PeerTransports = append(app.snapshot.PeerTransports, peer)
		}
		if *screenshotPeerRelay {
			peer := &app.snapshot.PeerTransports[1]
			peer.PathType, peer.RelayDevice, peer.LocalRelayProtocol = "peer_relay", "studio-laptop", ""
			app.snapshot.Mappings[3].Path = "peer_relay"
		}
		app.configText = previewConfig()
		app.seedPreview()
		app.metricPeerID = *screenshotNode
		app.dark = *screenshotDark
		app.themeID = presetForID(*screenshotTheme).ID
		if *screenshotEmpty {
			app.snapshot = core.Snapshot{Platform: core.DevicePlatformDesktop, EngineState: "stopped", SignalState: "disconnected"}
			app.configText = defaultConfig()
			app.history, app.peerLatencies, app.peerRates, app.events = nil, nil, nil, nil
		}
		switch *screenshotPage {
		case "services":
			app.page = pageServices
		case "settings":
			app.page = pageSettings
		case "appearance":
			app.page, app.settingsTab = pageSettings, 2
		case "logs":
			app.page = pageLogs
		case "punch":
			app.openPunch("preview-laptop")
		case "map", "traffic", "devices", "diagnostics", "voice":
			app.boardFocus = *screenshotPage
		}
	} else {
		app.engine = mobile.NewEngine(app)
		app.snapshot = core.Snapshot{Platform: core.DevicePlatformDesktop, EngineState: "stopped", SignalState: "disconnected", Mappings: []core.MappingSnapshot{}, PeerTransports: []core.PeerTransportSnapshot{}}
		app.configText = app.loadConfig()
		app.loadPreferences()
		if request, err := startRequest(app.configText); err == nil {
			if err = app.engine.ApplyConfig(request); err != nil {
				app.configError, app.configNoticeKind = commandErrorText(err.Error()), "error"
			}
		} else {
			app.configError, app.configNoticeKind = err.Error(), "error"
		}
	}
	if *screenshot != "" {
		if err := renderScreenshot(app, *screenshot, *screenshotWidth, *screenshotHeight); err != nil {
			log.Fatal(err)
		}
		return
	}

	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.WhenReady(func() {
		app.win = mygo.NewWindow(mygo.WindowOptions{
			Title: "Hole", Width: 1260, Height: 850, MinWidth: 900, MinHeight: 620,
			BackgroundColor: "#F6F5F1", Content: ui.View(app.view),
		})
		app.win.OnClose(func(e *mygo.CloseEvent) {
			e.PreventDefault()
			if app.tray != nil {
				app.win.Hide()
			} else {
				app.win.Update(func() {
					if app.configSaving {
						app.setToast("配置正在保存，请完成后再退出")
						return
					}
					app.confirm("退出 Hole", "系统托盘不可用。退出将停止连接和语音，未保存的修改将丢失。", func() { go app.quit() })
				})
			}
		})
		mygo.GlobalShortcut.Register("CmdOrCtrl+Shift+Space", func() { app.win.Show() })
		if !*preview {
			app.installTray()
			app.refreshAudioDevices()
			go app.poll()
			if app.resumeOnOpen && app.resumeRequest {
				text := app.configText
				go app.toggleConnection(text)
			}
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
	if app.engine != nil {
		app.closeAudio()
		_ = app.engine.Close()
	}
}

func renderScreenshot(app *desktopApp, path string, width, height int) error {
	if strings.EqualFold(filepath.Ext(path), ".gif") {
		return renderAnimation(app, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	view := ui.NewTester(app.view, width, height)
	view.Advance(1400 * time.Millisecond)
	return png.Encode(file, view.Image())
}

func (a *desktopApp) installTray() {
	icon := trayPNG()
	var err error
	a.tray, err = mygo.NewTray(mygo.TrayOptions{ID: "hole.desktop", Icon: icon, ToolTip: "Hole"})
	if err != nil {
		log.Printf("tray unavailable: %v", err)
		a.setToast("系统托盘不可用，关闭窗口时将询问是否退出")
		return
	}
	a.updateTray()
}

func trayPNG() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			dx, dy := x-16, y-16
			if dx*dx+dy*dy <= 12*12 {
				img.Set(x, y, color.NRGBA{R: 36, G: 40, B: 44, A: 255})
			}
		}
	}
	var out bytes.Buffer
	_ = png.Encode(&out, img)
	return out.Bytes()
}

func (a *desktopApp) poll() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if a.engine == nil {
			return
		}
		var s core.Snapshot
		if err := json.Unmarshal([]byte(a.engine.SnapshotJSON()), &s); err != nil {
			continue
		}
		a.updateSnapshot(s)
	}
}

func (a *desktopApp) updateSnapshot(snapshot core.Snapshot) {
	update := func() {
		a.mu.Lock()
		a.recordSnapshot(snapshot, time.Now())
		a.snapshot = snapshot
		a.mu.Unlock()
		a.updateTray()
	}
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Update(update)
	} else {
		update()
	}
}

func (a *desktopApp) toggleConnection(text string) {
	a.mu.Lock()
	if a.busy || a.engine == nil {
		a.mu.Unlock()
		return
	}
	a.busy = true
	running := a.snapshot.RunRequested
	a.mu.Unlock()
	defer func() { a.mu.Lock(); a.busy = false; a.mu.Unlock(); a.refresh() }()
	var err error
	if running {
		a.mu.Lock()
		a.audioDesired = false
		a.mu.Unlock()
		a.closeAudio()
		err = a.engine.Stop()
	} else {
		cfg, parseErr := parseDesktopConfig(text)
		var request string
		err = parseErr
		if err == nil {
			request, err = startRequest(text)
		}
		if err == nil {
			err = a.engine.Start(request)
		}
		if err == nil {
			a.mu.Lock()
			a.audioDesired = cfg.Voice.Enabled
			a.mu.Unlock()
			if cfg.Voice.Enabled {
				a.restartAudio()
			}
		}
	}
	if err != nil {
		a.setToast(err.Error())
	} else {
		a.mu.Lock()
		a.resumeRequest = !running
		a.mu.Unlock()
		if a.win != nil && !a.win.IsDestroyed() {
			a.win.Update(a.savePreferences)
		} else {
			a.savePreferences()
		}
	}
}

func (a *desktopApp) quit() {
	a.mu.Lock()
	a.resumeRequest = a.resumeOnOpen && a.snapshot.RunRequested
	a.audioDesired = false
	a.mu.Unlock()
	a.savePreferences()
	a.closeAudio()
	if a.engine != nil {
		_ = a.engine.Stop()
	}
	mygo.App.Quit()
}

func startRequest(text string) (string, error) {
	full, err := parseDesktopConfig(text)
	if err != nil {
		return "", err
	}
	if err = full.Validate(); err != nil {
		return "", err
	}
	text, err = desktopConfigText(text, true)
	if err != nil {
		return "", err
	}
	cfg, err := core.ParseConfig([]byte(text))
	if err != nil {
		return "", err
	}
	if err = cfg.Validate(); err != nil {
		return "", err
	}
	if cfg.Relay.Serve.Enabled {
		return "", errors.New("中继服务器模式未纳入此桌面 GUI")
	}
	if cfg.Transport.FixedEndpoint != nil {
		return "", errors.New("固定入口直连未纳入此桌面 GUI")
	}
	if cfg.Voice.Server != "" || cfg.Voice.ForwardOnly {
		return "", errors.New("Minecraft 语音转发配置未纳入此桌面 GUI")
	}
	for _, p := range cfg.Provide {
		if p.Discovery != "" || p.Minecraft != (core.MinecraftMetadata{}) {
			return "", errors.New("Minecraft 配置未纳入此桌面 GUI")
		}
	}
	cfg.Provide = append([]core.Provide{}, cfg.Provide...)
	cfg.Consume = append([]core.Consume{}, cfg.Consume...)
	type provideWire struct {
		ID      string `json:"id"`
		Service string `json:"service"`
	}
	type consumeWire struct {
		ID     string `json:"id"`
		Expose string `json:"expose"`
	}
	provides := make([]provideWire, 0, len(cfg.Provide))
	for _, p := range cfg.Provide {
		provides = append(provides, provideWire{ID: p.ID, Service: fmt.Sprintf("%s://%s", p.Service.Protocol, net.JoinHostPort(p.Service.Addr, fmt.Sprint(p.Service.Port)))})
	}
	consumes := make([]consumeWire, 0, len(cfg.Consume))
	for _, p := range cfg.Consume {
		consumes = append(consumes, consumeWire{ID: p.ID, Expose: net.JoinHostPort(p.Expose.Addr, fmt.Sprint(p.Expose.Port))})
	}
	type runtimeConfig struct {
		Room                string               `json:"room"`
		Password            string               `json:"password"`
		Token               string               `json:"token"`
		DeviceName          string               `json:"device_name"`
		SessionTimeout      string               `json:"session_timeout"`
		CandidateInterfaces []string             `json:"candidate_interfaces"`
		CandidateAddresses  []string             `json:"candidate_addresses"`
		Provide             []provideWire        `json:"provide"`
		Consume             []consumeWire        `json:"consume"`
		Transport           core.TransportConfig `json:"transport"`
		ICE                 core.ICEConfig       `json:"ice"`
		TURN                core.TURNConfig      `json:"turn"`
		Relay               core.RelayConfig     `json:"relay"`
		Voice               core.VoiceConfig     `json:"voice"`
	}
	type request struct {
		APIVersion int           `json:"api_version"`
		ServerURL  string        `json:"server_url"`
		Config     runtimeConfig `json:"config"`
	}
	payload := request{APIVersion: core.APIVersion, ServerURL: cfg.ServerURL, Config: runtimeConfig{
		Room: cfg.Room, Password: cfg.Password, Token: cfg.Token, DeviceName: cfg.DeviceName,
		SessionTimeout: cfg.SessionTimeout.String(), CandidateInterfaces: cfg.CandidateInterfaces, CandidateAddresses: cfg.CandidateAddresses,
		Provide: provides, Consume: consumes, Transport: cfg.Transport, ICE: cfg.ICE, TURN: cfg.TURN, Relay: cfg.Relay, Voice: cfg.Voice,
	}}
	b, err := json.Marshal(payload)
	return string(b), err
}

func (a *desktopApp) startNAT() {
	if a.engine == nil {
		return
	}
	if err := a.engine.StartNATProbe("{}"); err != nil {
		a.setToast(err.Error())
	} else {
		a.setToast("NAT 检测已启动")
	}
}

func (a *desktopApp) cancelNAT() {
	if a.engine != nil {
		if err := a.engine.CancelNATProbe(); err != nil {
			a.setToast(err.Error())
		}
		a.refresh()
	}
}

func (a *desktopApp) renominate() {
	if a.engine != nil {
		if err := a.engine.RenominateTransports(); err != nil {
			a.setToast(err.Error())
		} else {
			a.setToast("已请求重新协商设备路径")
		}
		a.refresh()
	}
}

func (a *desktopApp) openPunch(id string) {
	a.punch = core.NATPunchProcess{TransportID: id}
	a.punchMotion, a.punchRefreshAt = punchMotion{}, time.Time{}
	a.punchID, a.page = id, pagePunch
	if a.preview {
		a.punch = previewPunchProcess(4400 * time.Millisecond)
		a.punch.TransportID = id
	}
	for _, peer := range a.snapshot.PeerTransports {
		if peer.TransportID == id {
			a.punch.PeerID = peer.PeerID
			break
		}
	}
	a.refreshPunch()
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Update(func() {})
	}
}

func (a *desktopApp) refreshPunch() {
	if a.engine == nil || a.punchID == "" {
		return
	}
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Update(a.updatePunchOnMain)
	} else {
		a.updatePunchOnMain()
	}
}

func (a *desktopApp) updatePunchOnMain() {
	if a.engine == nil || a.punchID == "" {
		return
	}
	var process core.NATPunchProcess
	if json.Unmarshal([]byte(a.engine.NATPunchProcessJSON(a.punchID, "0")), &process) == nil {
		a.punch = process
	}
}

func (a *desktopApp) exportPunch() {
	if a.punchID != "" && a.engine != nil {
		a.saveDocument("导出打洞过程", "hole-punch.json", a.engine.NATPunchProcessJSON(a.punchID, "0"), "json")
	}
}

func (a *desktopApp) exportSnapshot() {
	if a.engine != nil {
		a.saveDocument("导出运行快照", "hole-snapshot.json", a.engine.SnapshotJSON(), "json")
	}
}

func (a *desktopApp) saveDocument(title, name, text, ext string) {
	path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: a.win, Title: title, DefaultPath: name,
		Filters: []mygo.FileFilter{{Name: strings.ToUpper(ext), Extensions: []string{ext}}}})
	if err != nil || path == "" {
		if err != nil {
			a.setToast(err.Error())
		}
		return
	}
	if err = os.WriteFile(path, []byte(text), 0600); err != nil {
		a.setToast(err.Error())
		return
	}
	_ = os.Chmod(path, 0600)
	a.setToast("文件已导出到 " + filepath.Base(path))
}

func (a *desktopApp) currentAudio() *voiceAudio {
	a.audioMu.Lock()
	defer a.audioMu.Unlock()
	return a.audio
}

func (a *desktopApp) closeAudio() {
	a.audioOpMu.Lock()
	defer a.audioOpMu.Unlock()
	a.closeAudioLocked()
}

func (a *desktopApp) closeAudioLocked() {
	a.audioMu.Lock()
	current := a.audio
	a.audio = nil
	a.audioMu.Unlock()
	if current != nil {
		current.Close()
	}
}

func (a *desktopApp) restartAudio() {
	a.audioOpMu.Lock()
	defer a.audioOpMu.Unlock()
	a.mu.Lock()
	desired := a.audioDesired
	muted, input, output := a.audioMuted, a.audioInput, a.audioOutput
	a.mu.Unlock()
	if a.engine == nil || !desired {
		a.setVoiceError("请先启动连接并启用语音")
		return
	}
	a.closeAudioLocked()
	device, err := openVoiceAudio(a.engine, muted, input, output)
	if err != nil {
		a.setVoiceError(err.Error())
		return
	}
	a.mu.Lock()
	current := a.audioDesired && a.audioInput.ID == input.ID && a.audioOutput.ID == output.ID
	a.mu.Unlock()
	if !current {
		device.Close()
		return
	}
	a.audioMu.Lock()
	a.audio = device
	a.audioMu.Unlock()
	a.setVoiceError("")
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Update(func() {})
	}
}

func (a *desktopApp) setVoiceError(message string) {
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Update(func() { a.voiceError = message })
	} else {
		a.voiceError = message
	}
}

func (a *desktopApp) toggleMute() {
	a.audioOpMu.Lock()
	defer a.audioOpMu.Unlock()
	device := a.currentAudio()
	if device == nil {
		return
	}
	muted := !device.Muted()
	if err := device.SetMuted(muted); err != nil {
		a.setVoiceError(err.Error())
		return
	}
	a.mu.Lock()
	a.audioMuted = muted
	a.mu.Unlock()
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Update(a.updateTray)
	}
}

func (a *desktopApp) validateConfig() {
	if err := a.syncDraft(); err != nil {
		a.configError, a.configNoticeKind = err.Error(), "error"
		return
	}
	_, err := startRequest(a.draftText)
	if err != nil {
		a.configError, a.configNoticeKind = err.Error(), "error"
		a.setToast("配置校验未通过")
	} else {
		a.configError, a.configNoticeKind = "校验通过", "success"
		a.setToast("配置有效，可以连接")
	}
}

func (a *desktopApp) refresh() {
	if a.engine == nil {
		return
	}
	var s core.Snapshot
	if json.Unmarshal([]byte(a.engine.SnapshotJSON()), &s) == nil {
		a.updateSnapshot(s)
	}
}

func (a *desktopApp) setToast(s string) {
	s = commandErrorText(s)
	win := a.win
	if win != nil && !win.IsDestroyed() {
		win.Update(func() { a.toast = s })
		time.AfterFunc(4*time.Second, func() {
			if !win.IsDestroyed() {
				win.Update(func() {
					if a.toast == s {
						a.toast = ""
					}
				})
			}
		})
	} else {
		a.toast = s
	}
}

func (a *desktopApp) loadConfig() string {
	data, err := os.ReadFile(a.configPath)
	if err == nil {
		return string(data)
	}
	return "server:\n  url: wss://HOST/ws\n  password: SIGNAL_PASSWORD\nroom:\n  name: ROOM\n  password: ROOM_PASSWORD\ndevice_name: desktop\nsession_timeout: 10m\nice:\n  port_mapping: auto\n  stun_urls:\n    - stun:stun.cloudflare.com:3478\nturn:\n  mode: worker\nvoice:\n  enabled: false\nprovide: []\nconsume: []\n"
}

func (a *desktopApp) loadPreferences() {
	data, err := os.ReadFile(a.prefsPath)
	if err != nil {
		return
	}
	var prefs struct {
		Dark          bool   `json:"dark"`
		Theme         string `json:"theme"`
		ReduceMotion  bool   `json:"reduce_motion"`
		ResumeOnOpen  bool   `json:"resume_on_open"`
		ResumeRequest bool   `json:"resume_requested"`

		AudioInput  voiceAudioDevice `json:"voice_input_device"`
		AudioOutput voiceAudioDevice `json:"voice_output_device"`
	}
	if json.Unmarshal(data, &prefs) == nil {
		a.dark, a.reduceMotion = prefs.Dark, prefs.ReduceMotion
		a.themeID = presetForID(prefs.Theme).ID
		a.resumeOnOpen, a.resumeRequest = prefs.ResumeOnOpen, prefs.ResumeRequest
		a.audioInput, a.audioOutput = prefs.AudioInput, prefs.AudioOutput
	}
}

func (a *desktopApp) savePreferences() {
	if a.preview {
		return
	}
	if err := os.MkdirAll(filepath.Dir(a.prefsPath), 0700); err != nil {
		a.setToast(err.Error())
		return
	}
	a.mu.Lock()
	resumeRequest := a.resumeRequest
	input, output := a.audioInput, a.audioOutput
	a.mu.Unlock()
	prefs := struct {
		Dark          bool   `json:"dark"`
		Theme         string `json:"theme"`
		ReduceMotion  bool   `json:"reduce_motion"`
		ResumeOnOpen  bool   `json:"resume_on_open"`
		ResumeRequest bool   `json:"resume_requested"`

		AudioInput  voiceAudioDevice `json:"voice_input_device"`
		AudioOutput voiceAudioDevice `json:"voice_output_device"`
	}{Dark: a.dark, Theme: presetForID(a.themeID).ID, ReduceMotion: a.reduceMotion, ResumeOnOpen: a.resumeOnOpen, ResumeRequest: resumeRequest, AudioInput: input, AudioOutput: output}
	data, err := json.MarshalIndent(prefs, "", "  ")
	if err == nil {
		err = os.WriteFile(a.prefsPath, append(data, '\n'), 0600)
	}
	if err != nil {
		a.setToast(err.Error())
		return
	}
	_ = os.Chmod(a.prefsPath, 0600)
}

func (a *desktopApp) saveConfig(text string) (bool, error) {
	request, err := startRequest(text)
	if err != nil {
		return false, fmt.Errorf("配置校验未通过：%w", err)
	}
	cfg, err := parseDesktopConfig(text)
	if err != nil {
		return false, err
	}
	if a.preview {
		return true, nil
	}
	a.mu.Lock()
	running := a.snapshot.RunRequested
	a.mu.Unlock()
	if a.engine != nil {
		if err = a.engine.ApplyConfig(request); err != nil {
			return false, fmt.Errorf("应用失败，仍保留原配置：%w", err)
		}
	}
	if running {
		a.mu.Lock()
		a.audioDesired = cfg.Voice.Enabled
		a.mu.Unlock()
		if !cfg.Voice.Enabled {
			a.closeAudio()
		} else if a.currentAudio() == nil {
			a.restartAudio()
		}
	}
	if err := writeConfigFile(a.configPath, text); err != nil {
		return true, fmt.Errorf("配置已应用，但文件保存失败；请重试保存：%w", err)
	}
	return true, nil
}

func (a *desktopApp) openConfig() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: "打开配置", Filters: []mygo.FileFilter{{Name: "Hole 配置", Extensions: []string{"yaml", "yml", "json"}}}})
	if err != nil || len(paths) == 0 {
		return
	}
	info, err := os.Stat(paths[0])
	if err != nil {
		a.setToast(err.Error())
		return
	}
	if info.Size() > 128*1024 {
		a.setToast("配置文件超过 128 KiB")
		return
	}
	b, err := os.ReadFile(paths[0])
	if err != nil {
		a.setToast(err.Error())
		return
	}
	text := string(b)
	if len(b) > 128*1024 {
		a.setToast("配置文件超过 128 KiB")
		return
	}
	if strings.EqualFold(filepath.Ext(paths[0]), ".json") {
		var metadata struct {
			Format string `json:"format"`
		}
		_ = json.Unmarshal(b, &metadata)
		var converted string
		var convertErr error
		if metadata.Format == "hole-desktop-backup" {
			converted, convertErr = legacyDesktopBackupToConfig(text)
		} else {
			converted, convertErr = androidBackupToConfig(text)
		}
		if convertErr == nil {
			text = converted
		}
	}
	a.win.Update(func() {
		a.draftText, a.draftBase, a.draftLoaded = text, a.configText, true
		a.formSource = ""
		a.form = connectionForm{}
		a.formInitial = a.form
		a.loadForm()
		a.page = pageSettings
		a.settingsTab = 4
		a.configError, a.configNoticeKind = "已载入草稿，保存后生效："+filepath.Base(paths[0]), "info"
	})
}

type portableAndroidConfig struct {
	SchemaVersion int `json:"schemaVersion"`
	Voice         struct {
		Enabled bool   `json:"enabled"`
		Group   string `json:"group"`
	} `json:"voice"`
	Connection struct {
		ServerURL           string               `json:"serverUrl"`
		Room                string               `json:"room"`
		DeviceName          string               `json:"deviceName"`
		SessionTimeout      string               `json:"sessionTimeout"`
		CandidateInterfaces []string             `json:"candidateInterfaces"`
		CandidateAddresses  []string             `json:"candidateAddresses"`
		AllowInsecureSignal bool                 `json:"allowInsecureSignal"`
		ICE                 core.ICEConfig       `json:"ice"`
		TURN                portableAndroidTURN  `json:"turn"`
		Relay               portableAndroidRelay `json:"relay"`
	} `json:"connection"`
	Provide []portableAndroidProvide `json:"provide"`
	Consume []portableAndroidConsume `json:"consume"`
}

type portableAndroidTURN struct {
	Mode     string              `json:"mode"`
	TTL      core.ConfigDuration `json:"ttl"`
	URLs     []string            `json:"urls"`
	Username string              `json:"username"`
	Order    []string            `json:"order"`
}

type portableAndroidRelay struct {
	Device string   `json:"device"`
	Order  []string `json:"order"`
	Serve  struct {
		Enabled       bool `json:"enabled"`
		MaxPairs      int  `json:"maxPairs"`
		BandwidthMbps int  `json:"bandwidthMbps"`
	} `json:"serve"`
}

type portableAndroidProvide struct {
	ID        string                 `json:"id"`
	Protocol  string                 `json:"protocol"`
	Host      string                 `json:"host"`
	Port      int                    `json:"port"`
	Enabled   bool                   `json:"enabled"`
	Discovery string                 `json:"discovery"`
	Minecraft core.MinecraftMetadata `json:"minecraft"`
}

type portableAndroidConsume struct {
	ID      string `json:"id"`
	Host    string `json:"host"`
	Port    int    `json:"port"`
	Enabled bool   `json:"enabled"`
}

func androidBackupToConfig(text string) (string, error) {
	if len(text) > 128*1024 {
		return "", errors.New("配置备份超过 128 KiB")
	}
	var envelope struct {
		Format         string                `json:"format"`
		Version        int                   `json:"version"`
		Config         portableAndroidConfig `json:"config"`
		Password       string                `json:"password"`
		Token          string                `json:"token"`
		TurnCredential string                `json:"turnCredential"`
	}
	if err := json.Unmarshal([]byte(text), &envelope); err != nil {
		return "", err
	}
	if envelope.Format != "hole-android-backup" || envelope.Version < 1 || envelope.Version > 2 {
		return "", errors.New("备份格式或版本不受支持")
	}
	c := envelope.Config
	if c.SchemaVersion < 1 || c.SchemaVersion > 2 {
		return "", errors.New("备份配置版本不受支持")
	}
	type backupProvide struct {
		Enabled   *bool                  `yaml:"enabled,omitempty"`
		ID        string                 `yaml:"id"`
		Service   string                 `yaml:"service"`
		Discovery string                 `yaml:"discovery,omitempty"`
		Minecraft core.MinecraftMetadata `yaml:"minecraft,omitempty"`
	}
	type backupConsume struct {
		Enabled *bool  `yaml:"enabled,omitempty"`
		ID      string `yaml:"id"`
		Expose  string `yaml:"expose"`
	}
	doc := struct {
		Server struct {
			URL      string `yaml:"url"`
			Password string `yaml:"password,omitempty"`
		} `yaml:"server"`
		Room struct {
			Name     string `yaml:"name"`
			Password string `yaml:"password,omitempty"`
		} `yaml:"room"`
		DeviceName          string           `yaml:"device_name"`
		SessionTimeout      string           `yaml:"session_timeout"`
		CandidateInterfaces []string         `yaml:"candidate_interfaces,omitempty"`
		CandidateAddresses  []string         `yaml:"candidate_addresses,omitempty"`
		ICE                 core.ICEConfig   `yaml:"ice"`
		TURN                core.TURNConfig  `yaml:"turn"`
		Relay               core.RelayConfig `yaml:"relay,omitempty"`
		Voice               core.VoiceConfig `yaml:"voice"`
		Provide             []backupProvide  `yaml:"provide"`
		Consume             []backupConsume  `yaml:"consume"`
	}{}
	doc.Server.URL, doc.Server.Password = c.Connection.ServerURL, envelope.Password
	doc.Room.Name, doc.Room.Password = c.Connection.Room, envelope.Token
	doc.DeviceName, doc.SessionTimeout = c.Connection.DeviceName, c.Connection.SessionTimeout
	doc.CandidateInterfaces = c.Connection.CandidateInterfaces
	doc.CandidateAddresses = c.Connection.CandidateAddresses
	doc.ICE = c.Connection.ICE
	doc.TURN = core.TURNConfig{Mode: c.Connection.TURN.Mode, TTL: c.Connection.TURN.TTL, URLs: c.Connection.TURN.URLs,
		Username: c.Connection.TURN.Username, Credential: envelope.TurnCredential, Order: c.Connection.TURN.Order}
	doc.Relay = core.RelayConfig{Device: c.Connection.Relay.Device, Order: c.Connection.Relay.Order,
		Serve: core.RelayServeConfig{Enabled: c.Connection.Relay.Serve.Enabled,
			MaxPairs: c.Connection.Relay.Serve.MaxPairs, BandwidthMbps: c.Connection.Relay.Serve.BandwidthMbps}}
	doc.Voice = core.VoiceConfig{Enabled: c.Voice.Enabled, Group: c.Voice.Group}
	doc.Provide, doc.Consume = []backupProvide{}, []backupConsume{}
	for _, p := range c.Provide {
		var disabled *bool
		if !p.Enabled {
			value := false
			disabled = &value
		}
		doc.Provide = append(doc.Provide, backupProvide{Enabled: disabled, ID: p.ID, Service: fmt.Sprintf("%s://%s", p.Protocol, net.JoinHostPort(p.Host, fmt.Sprint(p.Port))), Discovery: p.Discovery, Minecraft: p.Minecraft})
	}
	for _, p := range c.Consume {
		var disabled *bool
		if !p.Enabled {
			value := false
			disabled = &value
		}
		doc.Consume = append(doc.Consume, backupConsume{Enabled: disabled, ID: p.ID, Expose: net.JoinHostPort(p.Host, fmt.Sprint(p.Port))})
	}
	b, err := yaml.Marshal(doc)
	return string(b), err
}

func legacyDesktopBackupToConfig(text string) (string, error) {
	if len(text) > 128*1024 {
		return "", errors.New("桌面备份超过 128 KiB")
	}
	var backup struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
		Config  struct {
			SchemaVersion int `json:"schema_version"`
			Voice         struct {
				Enabled bool   `json:"enabled"`
				Group   string `json:"group"`
			} `json:"voice"`
			Connection struct {
				ServerURL           string               `json:"serverUrl"`
				Room                string               `json:"room"`
				DeviceName          string               `json:"deviceName"`
				SessionTimeout      string               `json:"sessionTimeout"`
				CandidateInterfaces []string             `json:"candidateInterfaces"`
				CandidateAddresses  []string             `json:"candidateAddresses"`
				AllowInsecureSignal bool                 `json:"allowInsecureSignal"`
				ICE                 core.ICEConfig       `json:"ice"`
				TURN                portableAndroidTURN  `json:"turn"`
				Relay               portableAndroidRelay `json:"relay"`
			} `json:"connection"`
			Provide []portableAndroidProvide `json:"provide"`
			Consume []portableAndroidConsume `json:"consume"`
		} `json:"config"`
		Secrets struct {
			Password       string `json:"password"`
			Token          string `json:"token"`
			TURNCredential string `json:"turn_credential"`
		} `json:"secrets"`
	}
	if err := json.Unmarshal([]byte(text), &backup); err != nil {
		return "", err
	}
	if backup.Format != "hole-desktop-backup" || backup.Version != 1 || backup.Config.SchemaVersion != 1 {
		return "", errors.New("旧桌面备份格式或版本不受支持")
	}
	c := backup.Config
	config := portableAndroidConfig{SchemaVersion: 2, Voice: c.Voice, Provide: c.Provide, Consume: c.Consume}
	config.Connection.ServerURL = c.Connection.ServerURL
	config.Connection.Room = c.Connection.Room
	config.Connection.DeviceName = c.Connection.DeviceName
	config.Connection.SessionTimeout = c.Connection.SessionTimeout
	config.Connection.CandidateInterfaces = c.Connection.CandidateInterfaces
	config.Connection.CandidateAddresses = c.Connection.CandidateAddresses
	config.Connection.AllowInsecureSignal = c.Connection.AllowInsecureSignal
	config.Connection.ICE = c.Connection.ICE
	config.Connection.TURN = c.Connection.TURN
	config.Connection.Relay = c.Connection.Relay
	converted := struct {
		Format         string                `json:"format"`
		Version        int                   `json:"version"`
		Config         portableAndroidConfig `json:"config"`
		Password       string                `json:"password"`
		Token          string                `json:"token"`
		TurnCredential string                `json:"turnCredential"`
	}{"hole-android-backup", 2, config, backup.Secrets.Password, backup.Secrets.Token, backup.Secrets.TURNCredential}
	b, err := json.Marshal(converted)
	if err != nil {
		return "", err
	}
	return androidBackupToConfig(string(b))
}

func (a *desktopApp) exportConfigBackup() {
	text := a.configText
	includeSecrets := a.backupSecrets
	if _, err := startRequest(text); err != nil {
		a.setToast(err.Error())
		return
	}
	cfg, err := parseDesktopConfig(text)
	if err != nil {
		a.setToast(err.Error())
		return
	}
	include := func(value string) *string {
		if !includeSecrets {
			return nil
		}
		return &value
	}
	type storedProvide struct {
		EntryID   string                 `json:"entryId"`
		ID        string                 `json:"id"`
		Protocol  string                 `json:"protocol"`
		Host      string                 `json:"host"`
		Port      int                    `json:"port"`
		Enabled   bool                   `json:"enabled"`
		Discovery string                 `json:"discovery,omitempty"`
		Minecraft core.MinecraftMetadata `json:"minecraft,omitempty"`
	}
	type storedConsume struct {
		EntryID string `json:"entryId"`
		ID      string `json:"id"`
		Host    string `json:"host"`
		Port    int    `json:"port"`
		Enabled bool   `json:"enabled"`
	}
	provides := make([]storedProvide, 0, len(cfg.Provide))
	for i, p := range cfg.Provide {
		provides = append(provides, storedProvide{EntryID: fmt.Sprintf("desktop-provide-%d", i+1), ID: p.ID, Protocol: p.Service.Protocol, Host: p.Service.Addr, Port: p.Service.Port, Enabled: serviceEnabled(text, "provide", p.ID), Discovery: p.Discovery, Minecraft: p.Minecraft})
	}
	consumes := make([]storedConsume, 0, len(cfg.Consume))
	for i, p := range cfg.Consume {
		consumes = append(consumes, storedConsume{EntryID: fmt.Sprintf("desktop-consume-%d", i+1), ID: p.ID, Host: p.Expose.Addr, Port: p.Expose.Port, Enabled: serviceEnabled(text, "consume", p.ID)})
	}
	backupConfig := map[string]any{
		"schemaVersion": 2,
		"themeStyle":    "material", "themeMode": "light", "dynamicColor": false, "materialPalette": "blue", "miuixDynamicColor": false,
		"voice": cfg.Voice,
		"connection": map[string]any{
			"serverUrl": cfg.ServerURL, "room": cfg.Room, "deviceName": cfg.DeviceName, "sessionTimeout": cfg.SessionTimeout.String(),
			"candidateInterfaces": cfg.CandidateInterfaces, "candidateAddresses": cfg.CandidateAddresses, "passwordCipher": "", "tokenCipher": "",
			"allowInsecureSignal": cfg.Transport.AllowInsecureSignal, "ice": cfg.ICE,
			"turn":  map[string]any{"mode": cfg.TURN.Mode, "ttl": cfg.TURN.TTL, "urls": cfg.TURN.URLs, "username": cfg.TURN.Username, "order": cfg.TURN.Order},
			"relay": cfg.Relay, "turnCredentialCipher": "",
		},
		"provide": provides, "consume": consumes,
	}
	backup := map[string]any{"format": "hole-android-backup", "version": 2, "config": backupConfig, "resumeAfterBoot": false}
	if password := include(cfg.Password); password != nil {
		backup["password"] = *password
	}
	if token := include(cfg.Token); token != nil {
		backup["token"] = *token
	}
	if credential := include(cfg.TURN.Credential); credential != nil {
		backup["turnCredential"] = *credential
	}
	b, err := json.MarshalIndent(backup, "", "  ")
	if err != nil {
		a.setToast(err.Error())
		return
	}
	a.saveDocument("导出 Android 配置备份", "hole-backup.json", string(b), "json")
}

func defaultConfigPath() string {
	if dir := os.Getenv("HOLE_DESKTOP_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "config.yaml")
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "hole-desktop", "config.yaml")
}

func statusLabel(s core.Snapshot) string {
	if s.RunRequested {
		return signalLabel(s.SignalState)
	}
	return "未连接"
}
func stateColor(state string, look appearance) ui.Color {
	if state == "active" || state == "running" || state == "joined" || state == "connected" {
		return successColor(look)
	}
	if state == "error" {
		return dangerColor(look)
	}
	return muted(look)
}
func signalLabel(s string) string {
	switch s {
	case "joined":
		return "已加入房间"
	case "joining":
		return "正在加入"
	case "reconnecting":
		return "重新连接中"
	case "delegated":
		return "信令已委托"
	case "error":
		return "连接异常"
	default:
		return "等待连接"
	}
}
func mappingState(s string) string {
	if s == "disabled" {
		return "已停用"
	}
	if s == "active" {
		return "可用"
	}
	if s == "error" {
		return "异常"
	}
	if s == "stopped" {
		return "尚未启动"
	}
	return "等待对端"
}
func roleLabel(s string) string {
	if s == "provide" {
		return "提供"
	}
	return "访问"
}
func pathLabel(s string) string {
	switch s {
	case "direct":
		return "直连"
	case "relay":
		return "中继"
	case "peer_relay":
		return "设备中继"
	default:
		return valueOr(s, "协商中")
	}
}
func natType(s string) string {
	switch s {
	case "open":
		return "公网直连"
	case "firewall":
		return "防火墙过滤"
	case "full_cone":
		return "完全锥型"
	case "restricted_cone":
		return "地址受限"
	case "port_restricted_cone":
		return "端口受限"
	case "symmetric":
		return "对称型"
	default:
		return valueOr(s, "等待检测")
	}
}
func diagnosticTitle(d core.NATDiagnostic) string {
	if d.Title != "" {
		return d.Title
	}
	return "了解当前网络路径"
}
func diagnosticSummary(d core.NATDiagnostic) string {
	if d.Summary != "" {
		return d.Summary
	}
	return "运行 NAT 探测，查看映射行为与网络限制。结果用于诊断，不保证直连结果。"
}
func voiceStatus(s string) string {
	switch s {
	case "active", "joined":
		return "通话中"
	case "connecting":
		return "正在连接"
	case "disabled", "":
		return "未启用"
	default:
		return s
	}
}
func voiceIntro(s core.Snapshot) string {
	if s.Voice.Enabled {
		return "同一房间内启用语音的设备会自动加入通话；可在此选择音频设备和控制静音。"
	}
	return "在连接配置中开启 voice.enabled，让同一房间内的设备自动加入语音。"
}
func activeMappings(s core.Snapshot) int {
	n := 0
	for _, m := range s.Mappings {
		if m.State == "active" {
			n++
		}
	}
	return n
}
func tcpSessions(s core.Snapshot) uint64 {
	var n uint64
	for _, m := range s.Mappings {
		n += m.TCPSessions
	}
	return n
}
func udpSessions(s core.Snapshot) uint64 {
	var n uint64
	for _, m := range s.Mappings {
		n += m.UDPSessions
	}
	return n
}
func sumSent(s core.Snapshot) uint64 {
	var n uint64
	for _, p := range s.PeerTransports {
		n += p.BytesSent
	}
	return n
}
func sumReceived(s core.Snapshot) uint64 {
	var n uint64
	for _, p := range s.PeerTransports {
		n += p.BytesReceived
	}
	return n
}
func pathCount(s core.Snapshot, path string) int {
	n := 0
	for _, p := range s.PeerTransports {
		if p.PathType == path {
			n++
		}
	}
	return n
}
func relayCount(s core.Snapshot) int {
	n := 0
	for _, p := range s.PeerTransports {
		if p.PathType != "direct" {
			n++
		}
	}
	return n
}
func formatBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
func valueOr(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
