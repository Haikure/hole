package main

import (
	"github.com/egoist/mygo/ui"
	"hole/core"
)

type connectionHelp struct {
	Title, Detail, Raw, Kind, Action string
}

func explainFault(f *core.Fault, scope string) connectionHelp {
	if f == nil {
		return connectionHelp{}
	}
	h := connectionHelp{Title: "连接出现问题", Detail: "查看下方原始信息及运行日志，确认失败发生在哪一步。", Raw: f.Message, Kind: "error", Action: "logs"}
	switch f.Code {
	case "signal_auth_failed":
		h.Title, h.Detail, h.Action = "信令服务器认证失败", "请核对信令密码是否与服务器一致；房间密码是另一项配置。", "settings"
	case "invalid_token":
		h.Title, h.Detail, h.Action = "房间密码不匹配", "请核对房间号和房间密码，与已加入该房间的设备保持一致。", "settings"
	case "member_limit":
		h.Title, h.Detail = "房间设备数量已达上限", "请断开不再使用的设备，或使用其他房间。"
	case "address_in_use":
		h.Title, h.Detail, h.Action = "本机端口已被占用", "请更换服务的本机访问端口，或关闭占用该端口的程序。", "services"
	case "network_error":
		if scope == "signal" {
			h.Title, h.Detail, h.Action = "暂时无法连接信令服务器", "请检查本机网络、服务器地址和服务器可用性；具体原因见下方原始信息。", "settings"
		} else {
			h.Title, h.Detail, h.Action = "设备或服务网络连接失败", "请检查对端是否在线、目标服务是否启动，以及防火墙是否允许连接。", "diagnostics"
		}
	case "worker_upgrade_required", "peer_upgrade_required", "protocol_mismatch":
		h.Title, h.Detail = "连接协议不兼容", "请检查两端客户端与 Worker 的版本，按原始信息更新对应组件。"
	case "peer_identity_mismatch":
		h.Title, h.Detail, h.Action = "对端身份验证失败", "请核对两端房间和房间密码，并确认连接的是预期设备。", "settings"
	case "turn_request_timeout", "relay_credentials_unavailable":
		h.Title, h.Detail, h.Action = "中继凭据尚未就绪", "请检查 TURN 配置和服务器可用性；核心会继续按当前策略尝试连接。", "network"
	case "transport_limit", "session_limit":
		h.Title, h.Detail, h.Action = "连接数量已达上限", "请关闭不再使用的服务或会话，再检查资源限额配置。", "services"
	case "signal_backpressure":
		h.Title, h.Detail, h.Kind = "信令暂时拥塞", "核心正在恢复连接，可稍后查看状态；持续出现时请检查服务器负载。", "warning"
	}
	return h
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
		if h.Raw != "" {
			ui.Text(c, h.Raw).FillWidth().FontSize(12).TextColor(muted(a.appearance()))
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
