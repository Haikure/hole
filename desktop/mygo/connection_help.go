package main

import (
	"encoding/json"
	"strings"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

type connectionHelp struct {
	Title, Detail, Raw, Kind, Action, Code string
}

// mobile commands return a JSON fault, sometimes wrapped by an operation
// prefix. Keep that prefix and the original code/message out of JSON syntax.
func commandErrorText(raw string) string {
	start := strings.IndexByte(raw, '{')
	if start < 0 {
		return raw
	}
	var fault core.Fault
	if json.Unmarshal([]byte(raw[start:]), &fault) != nil || fault.Code == "" {
		return raw
	}
	help := core.ExplainFault(fault.Code, "")
	return raw[:start] + help.Title + "\n" + help.Hint + "\n" + fault.Error()
}

func explainFault(f *core.Fault, scope string) connectionHelp {
	if f == nil {
		return connectionHelp{}
	}
	h := core.ExplainFault(f.Code, scope)
	return connectionHelp{Title: h.Title, Detail: h.Hint, Raw: f.Message, Kind: h.Severity, Action: h.Action, Code: f.Code}
}

func connectionProblem(s core.Snapshot) connectionHelp {
	if !s.RunRequested {
		return connectionHelp{}
	}
	if s.Error != nil {
		scope := "signal"
		if s.SignalState == "joined" || s.SignalState == "delegated" {
			scope = "peer"
		}
		return explainFault(s.Error, scope)
	}
	for _, m := range s.Mappings {
		if m.Listener != nil && m.Listener.Error != nil {
			return explainFault(m.Listener.Error, "service")
		}
		if m.Error != nil {
			return explainFault(m.Error, "service")
		}
	}
	for _, p := range s.PeerTransports {
		if p.Error != nil && !routeOnline(p.State) {
			return explainFault(p.Error, "peer")
		}
	}
	if s.SignalState == "joined" || s.SignalState == "delegated" {
		if len(s.PeerTransports) == 0 {
			return connectionHelp{Title: "已加入房间，等待设备建立通道", Detail: "请确认对端已连接同一服务器和房间，并使用相同房间密码。服务两端需要匹配的服务 ID；语音需要双方启用。", Kind: "info", Action: "services"}
		}
	} else if connectionPending(s) {
		return connectionHelp{Title: "正在连接或恢复连接", Detail: "核心正在自动重试。若长时间没有变化，请检查服务器配置并查看日志中的最近错误。", Kind: "info", Action: "logs"}
	}
	return connectionHelp{}
}

func (a *desktopApp) problemNotice(c *ui.Context, h connectionHelp) {
	if h.Title == "" {
		return
	}
	ui.Column(c).FillWidth().Padding(14).Gap(9).Radius(8).Background(sheet(a.appearance())).Children(func() {
		ui.Text(c, h.Title).FillWidth().FontSize(16).FontWeight(650).TextColor(noticeColor(h.Kind, a.appearance()))
		ui.Text(c, h.Detail).FillWidth().FontSize(13).TextColor(ink(a.appearance()))
		if h.Raw != "" || h.Code != "" {
			raw := h.Raw
			if h.Code != "" {
				raw = h.Code + ": " + raw
			}
			ui.Text(c, raw).FillWidth().FontSize(12).TextColor(muted(a.appearance()))
		}
		title := map[string]string{"settings": "检查连接配置", "network": "检查网络配置", "services": "检查服务", "diagnostics": "查看网络状态", "logs": "查看日志"}[h.Action]
		actionButton(c, iconArrow, title, false, a.appearance(), func() {
			switch h.Action {
			case "settings", "network":
				a.page = pageSettings
				if !a.draftDirty() {
					a.settingsTab = 0
					if h.Action == "network" {
						a.settingsTab = 1
					}
				}
			case "services":
				a.page = pageServices
			case "diagnostics":
				a.page, a.boardFocus = pageHome, "diagnostics"
			default:
				a.page = pageLogs
			}
		})
	})
}
