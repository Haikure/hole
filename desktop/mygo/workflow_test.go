package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
	"hole/mobile"
)

func TestConfigDraftAcrossEditors(t *testing.T) {
	a := &desktopApp{preview: true, configText: previewConfig()}
	a.loadForm()
	original := a.configIdentity()
	a.form.Room = "draft-room"
	a.page = pageSettings
	view := ui.NewTester(a.view, 900, 620)
	for _, title := range []string{"保存并应用", "撤销修改"} {
		r, ok := view.Find(title)
		if !ok || r.X < 0 || r.X+r.W > 900 || r.Y+r.H > 620 {
			t.Fatalf("dirty settings action clipped: %s %+v", title, r)
		}
	}
	a.switchSettingsTab(4)
	if !a.draftDirty() || a.configIdentity().Room != original.Room || !strings.Contains(a.draftText, "draft-room") {
		t.Fatal("form changes must reach the draft editor without changing the active room")
	}
	var err error
	a.draftText, err = updateConfig(a.draftText, map[string]any{"device_name": "draft-device"})
	if err != nil {
		t.Fatal(err)
	}
	a.switchSettingsTab(0)
	if a.form.Room != "draft-room" || a.form.Name != "draft-device" {
		t.Fatal("switching editors lost draft values")
	}
	a.applyForm()
	if a.draftDirty() || a.configIdentity().Room != "draft-room" || a.configNoticeKind != "success" {
		t.Fatal("accepted draft was not committed")
	}
	a.form.Room = "discard-me"
	a.resetDraft()
	if a.form.Room != "draft-room" || a.draftDirty() {
		t.Fatal("discard did not restore the accepted config")
	}
	a.draftText = "room: ["
	a.settingsTab = 4
	a.switchSettingsTab(0)
	if a.settingsTab != 4 || a.configNoticeKind != "error" {
		t.Fatal("invalid YAML must remain editable without silently replacing it")
	}
	a.requestQuit()
	if !a.confirmOpen {
		t.Fatal("quitting with a draft must ask before discarding it")
	}
	if _, err := startRequest(previewConfig() + "\n---\nroom: other\n"); err == nil {
		t.Fatal("desktop metadata handling weakened single-document validation")
	}
}

func TestDisabledServicesAndDeletionUndo(t *testing.T) {
	a := &desktopApp{preview: true, configText: previewConfig(), snapshot: previewSnapshot(), page: pageServices, reduceMotion: true}
	m := a.visibleMappings()[0]
	a.toggleService(m)
	if !a.confirmOpen || !serviceEnabled(a.configText, m.Role, m.ID) {
		t.Fatal("active service must require confirmation before stopping")
	}
	a.confirmAction()
	a.confirmAction, a.confirmOpen = nil, false
	if serviceEnabled(a.configText, m.Role, m.ID) {
		t.Fatal("service was not disabled")
	}
	request, err := startRequest(a.configText)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Config struct {
			Provide []struct {
				ID string `json:"id"`
			} `json:"provide"`
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(request), &wire); err != nil {
		t.Fatal(err)
	}
	for _, p := range wire.Config.Provide {
		if p.ID == m.ID {
			t.Fatal("disabled service reached the core")
		}
	}
	if len(a.visibleMappings()) != 4 {
		t.Fatal("disabled service disappeared from the UI")
	}
	a.servicesQuery, a.servicesRole = m.ID, "提供服务"
	if matches := a.matchingServices(a.visibleMappings()); len(matches) != 1 || matches[0].ID != m.ID {
		t.Fatal("service filters did not retain the matching disabled entry")
	}
	a.servicesQuery, a.servicesRole = "", "全部角色"
	cli, err := desktopConfigText(a.configText, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.ParseConfig([]byte(cli)); err != nil {
		t.Fatal("CLI export contains desktop fields", err)
	}
	before := a.configText
	m.TCPSessions, m.UDPSessions = 0, 0
	a.removeService(m)
	if len(a.visibleMappings()) != 3 {
		t.Fatal("deleted service still visible from a stale snapshot")
	}
	a.undoServiceRemoval()
	if a.configText != before || serviceEnabled(a.configText, m.Role, m.ID) {
		t.Fatal("undo failed to preserve the disabled entry")
	}
	view := ui.NewTester(a.view, 900, 620)
	a.confirm("取消删除", "确认窗口必须支持 Esc", func() { t.Fatal("cancel executed destructive action") })
	view.Frame()
	view.Key(0, ui.KeyEscape)
	view.Frame()
	if a.confirmOpen {
		t.Fatal("Escape did not dismiss confirmation")
	}
}

func TestConfigSaveFailureKeepsAcceptedStateExplicit(t *testing.T) {
	engine := mobile.NewEngine(nil)
	defer engine.Close()
	a := &desktopApp{engine: engine, configPath: t.TempDir()}
	applied, err := a.saveConfig(previewConfig())
	if !applied || err == nil || !strings.Contains(err.Error(), "文件保存失败") {
		t.Fatalf("applied=%v err=%v", applied, err)
	}
	a.configPath = filepath.Join(t.TempDir(), "config.yaml")
	applied, err = a.saveConfig(previewConfig())
	if !applied || err != nil {
		t.Fatalf("retry: applied=%v err=%v", applied, err)
	}
	data, err := os.ReadFile(a.configPath)
	if err != nil || string(data) != previewConfig() {
		t.Fatal("retry did not persist the configuration")
	}
	engine.Close()
	applied, err = a.saveConfig(previewConfig())
	if applied || err == nil || !strings.Contains(err.Error(), "应用失败") {
		t.Fatal("core rejection was reported as accepted")
	}
}

func TestExpandedDiagramAndSmallBoardReachability(t *testing.T) {
	a := &desktopApp{preview: true, configText: previewConfig(), snapshot: previewSnapshot(), reduceMotion: true}
	for i := 3; i < 9; i++ {
		p := a.snapshot.PeerTransports[0]
		p.PeerID, p.TransportID = fmt.Sprintf("device-%d", i), fmt.Sprintf("transport-%d", i)
		a.snapshot.PeerTransports = append(a.snapshot.PeerTransports, p)
	}
	view := ui.NewTester(a.view, 900, 620)
	if _, ok := view.Find("设备节点 device-8"); ok {
		t.Fatal("collapsed diagram must show at most six nodes")
	}
	board, ok := view.Find("设备路径")
	if !ok {
		t.Fatal("diagram board is missing")
	}
	view.ClickAt(board.X+28, board.Y+20)
	view.Advance(time.Second)
	if a.boardFocus != "map" {
		t.Fatal("clicking the diagram did not expand it")
	}
	view.Scroll(700, 420, 0, 1200)
	view.Frame()
	if _, ok := view.Find("设备节点 device-8"); !ok {
		t.Fatal("expanded diagram omitted remaining devices")
	}
	if err := view.Click("设备节点 device-8"); err != nil {
		t.Fatal(err)
	}
	if a.metricPeerID != "device-8" || a.boardFocus != "map" {
		t.Fatal("expanded node selection collapsed the diagram")
	}
	if err := view.Click("收起面板"); err != nil {
		t.Fatal(err)
	}
	view.Frame()
	view.Scroll(300, 450, 0, 1400)
	view.Frame()
	if err := view.Click("管理服务"); err != nil {
		t.Fatal("small board bottom actions are unreachable:", err)
	}
	if a.page != pageServices {
		t.Fatal("service navigation did not work after scrolling")
	}
}

func TestConnectionHelpUsesFaultScopeAndCurrentState(t *testing.T) {
	for _, tc := range []struct{ code, scope, title, action string }{
		{"signal_auth_failed", "signal", "信令服务器认证失败", "settings"},
		{"invalid_token", "signal", "房间密码不匹配", "settings"},
		{"address_in_use", "service", "本机端口已被占用", "services"},
		{"network_error", "signal", "暂时无法连接信令服务器", "settings"},
		{"network_error", "peer", "设备或服务网络连接失败", "diagnostics"},
		{"unknown_fault", "peer", "连接出现问题", "logs"},
		{"peer_auth_failed", "peer", "对端认证未通过", "settings"},
		{"network_dns_failed", "signal", "无法解析服务器地址", "network"},
		{"fixed_path_failed", "peer", "固定入口连接失败", "network"},
	} {
		h := explainFault(&core.Fault{Code: tc.code, Message: "original detail"}, tc.scope)
		if h.Title != tc.title || h.Action != tc.action || h.Raw != "original detail" {
			t.Fatalf("%s: %+v", tc.code, h)
		}
	}
	s := core.Snapshot{RunRequested: true, SignalState: "joined"}
	if h := connectionProblem(s); h.Kind != "info" || h.Action != "services" {
		t.Fatal("waiting peers should be explained without inventing a network failure")
	}
	s.RunRequested = false
	s.Error = &core.Fault{Code: "network_error"}
	if connectionProblem(s).Title != "" {
		t.Fatal("stopped connection displayed a stale failure")
	}
}

func TestCommandErrorTextDecodesBridgeFaultAndKeepsContext(t *testing.T) {
	raw := `应用失败，仍保留原配置：{"code":"invalid_config","message":"provide[0].service.port 无效"}`
	got := commandErrorText(raw)
	if !strings.HasPrefix(got, "应用失败，仍保留原配置：") || !strings.Contains(got, "invalid_config: provide[0].service.port 无效") || !strings.Contains(got, "请按原始错误修正配置") || strings.Contains(got, `"message"`) {
		t.Fatal(got)
	}
	if commandErrorText("plain failure") != "plain failure" {
		t.Fatal("unstructured error was replaced")
	}
}
