package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"gopkg.in/yaml.v3"
	"hole/core"
)

type connectionForm struct {
	URL, Password, Room, RoomPassword, Name, Timeout          string
	STUN, Interfaces, Addresses, PortMapping                  string
	TURNMode, TURNURLs, TURNUsername, TURNCredential, TURNTTL string
	RelayDevice, RelayOrder, VoiceGroup                       string
	Voice                                                     bool
}

type serviceForm struct {
	OriginalID, OriginalRole, ID, Role, Protocol, Host, Port string
}

func (a *desktopApp) configIdentity() connectionForm {
	cfg, _, err := a.configuredView()
	if err != nil {
		return connectionForm{Name: "本机"}
	}
	return connectionForm{Room: cfg.Room, Name: cfg.DeviceName, URL: cfg.ServerURL}
}

func (a *desktopApp) loadForm() {
	if !a.draftLoaded {
		a.draftText, a.draftBase, a.draftLoaded = a.configText, a.configText, true
	}
	if a.formSource == a.draftText {
		return
	}
	cfg, err := parseDesktopConfig(a.draftText)
	if err != nil {
		return
	}
	a.form = connectionForm{
		URL: cfg.ServerURL, Password: cfg.Password, Room: cfg.Room, RoomPassword: cfg.Token, Name: cfg.DeviceName, Timeout: cfg.SessionTimeout.String(),
		STUN: strings.Join(cfg.ICE.STUNURLs, "\n"), Interfaces: strings.Join(cfg.CandidateInterfaces, ", "), Addresses: strings.Join(cfg.CandidateAddresses, ", "), PortMapping: cfg.ICE.PortMapping,
		TURNMode: cfg.TURN.Mode, TURNURLs: strings.Join(cfg.TURN.URLs, "\n"), TURNUsername: cfg.TURN.Username, TURNCredential: cfg.TURN.Credential, TURNTTL: time.Duration(cfg.TURN.TTL).String(),
		RelayDevice: cfg.Relay.Device, RelayOrder: strings.Join(cfg.Relay.Order, ", "), VoiceGroup: cfg.Voice.Group, Voice: cfg.Voice.Enabled,
	}
	a.formSource, a.formInitial = a.draftText, a.form
}

// Update only edited keys, preserving shared-core options absent from the form.
func updateConfig(text string, values map[string]any) (string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", err
	}
	if doc == nil {
		return "", errors.New("配置内容为空")
	}
	for key, value := range values {
		parts := strings.Split(key, ".")
		current := doc
		for _, part := range parts[:len(parts)-1] {
			next, ok := current[part].(map[string]any)
			if !ok {
				next = map[string]any{}
				current[part] = next
			}
			current = next
		}
		current[parts[len(parts)-1]] = value
	}
	b, err := yaml.Marshal(doc)
	return string(b), err
}

func splitValues(value string) []string {
	values := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' })
	result := []string{}
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			result = append(result, v)
		}
	}
	return result
}

func (a *desktopApp) formConfig() (string, error) {
	f := a.form
	return updateConfig(a.draftText, map[string]any{
		"server.url": strings.TrimSpace(f.URL), "server.password": f.Password, "room.name": strings.TrimSpace(f.Room), "room.password": f.RoomPassword,
		"device_name": strings.TrimSpace(f.Name), "session_timeout": f.Timeout, "ice.stun_urls": splitValues(f.STUN), "ice.port_mapping": valueOr(f.PortMapping, "auto"),
		"candidate_interfaces": splitValues(f.Interfaces), "candidate_addresses": splitValues(f.Addresses), "turn.mode": valueOr(f.TURNMode, "worker"),
		"turn.urls": splitValues(f.TURNURLs), "turn.username": f.TURNUsername, "turn.credential": f.TURNCredential, "turn.ttl": valueOr(f.TURNTTL, "6h"),
		"relay.device": strings.TrimSpace(f.RelayDevice), "relay.order": splitValues(f.RelayOrder), "voice.enabled": f.Voice, "voice.group": f.VoiceGroup,
	})
}

func (a *desktopApp) applyForm() {
	if err := a.syncDraft(); err != nil {
		a.configError, a.configNoticeKind = err.Error(), "error"
		return
	}
	text := a.draftText
	if _, err := startRequest(text); err != nil {
		a.configError, a.configNoticeKind = err.Error(), "error"
		a.setToast("配置校验未通过")
		return
	}
	a.beginSave(text, nil)
}

func field(c *ui.Context, title string, value *string, placeholder string, secret bool, look appearance) {
	ui.Column(c).FillWidth().Gap(7).Children(func() {
		label(c, title, 12, muted(look))
		input := ui.TextInput(c, value).FillWidth().FontSize(14).Padding(11, 12).Background(paper(look)).Radius(7).Placeholder(placeholder)
		if secret {
			input.Password()
		}
	})
}

func (a *desktopApp) settings(c *ui.Context) {
	a.loadForm()
	pageHead(c, "偏好设置", "设置", "连接、传输与桌面行为", a.appearance(), func() {
		actionButton(c, iconFolder, "载入配置", false, a.appearance(), a.requestOpenConfig).Disabled(a.configSaving)
		if a.draftDirty() || a.configNeedsSave {
			label(c, "有未保存修改", 12, warningColor(a.appearance()))
			actionButton(c, iconBack, "撤销修改", false, a.appearance(), a.resetDraft).Disabled(a.configSaving || a.configNeedsSave)
		}
		if a.settingsTab == 0 || a.settingsTab == 1 || a.settingsTab == 4 {
			actionButton(c, iconSave, "保存并应用", true, a.appearance(), a.applyForm).Disabled(a.configSaving)
		}
	})
	ui.Row(c).FillWidth().Padding(0, 26, 16, 26).Gap(8).Children(func() {
		for i, title := range []string{"连接", "网络", "外观与行为", "备份", "高级配置"} {
			i := i
			b := ui.ButtonBase(c).Padding(8, 14).Radius(7).Disabled(a.configSaving).OnClick(func() { a.switchSettingsTab(i) })
			col := muted(a.appearance())
			if a.settingsTab == i {
				b.Background(sheet(a.appearance()))
				col = ink(a.appearance())
			}
			b.Children(func() { ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(col) })
		}
	})
	if a.configError != "" {
		ui.Text(c, a.configError).Padding(10, 26).FontSize(13).TextColor(noticeColor(a.configNoticeKind, a.appearance()))
	}
	ui.Box(c.Key("settings-content")).Grow(1).FillWidth().Clip().Children(func() {
		ui.Column(c.Key(a.settingsTab)).Absolute().Fill().Transition(a.slide()).Children(func() { a.settingsContent(c) })
	})
}

func (a *desktopApp) settingsContent(c *ui.Context) {
	if a.settingsTab == 4 {
		ui.Column(c).Grow(1).FillWidth().Padding(0, 26, 24, 26).Children(func() {
			ui.Column(c).Grow(1).FillWidth().Padding(22, 24).Background(contentSurface(a.appearance())).Radius(12).Gap(12).Disabled(a.configSaving).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					label(c, "共享核心 YAML / JSON 配置", 12, muted(a.appearance()))
					ui.Spacer(c)
					actionButton(c, iconCheck, "校验", false, a.appearance(), a.validateConfig)
				})
				ui.TextArea(c, &a.draftText).Grow(1).FillWidth().Padding(16).Radius(8).Background(paper(a.appearance())).TextColor(ink(a.appearance())).FontSize(13)
				label(c, "全部共享核心选项可在这里编辑。保存后同步应用到当前连接。", 11, muted(a.appearance()))
			})
		})
		return
	}
	ui.Column(c).Grow(1).FillWidth().Padding(0, 26, 24, 26).Children(func() {
		ui.Scroll(c).Grow(1).FillWidth().Background(contentSurface(a.appearance())).Radius(12).Children(func() {
			ui.Column(c).FillWidth().Padding(24).Gap(22).Disabled(a.configSaving).Children(func() {
				switch a.settingsTab {
				case 0:
					kicker(c, "信令与房间", a.appearance())
					ui.Column(c).Grid().Columns(2).FillWidth().Gap(18).Children(func() {
						field(c, "信令服务器", &a.form.URL, "wss://signal.example.net/ws", false, a.appearance())
						field(c, "信令密码", &a.form.Password, "服务器要求时填写", true, a.appearance())
						field(c, "房间号", &a.form.Room, "两端填写相同的房间号", false, a.appearance())
						field(c, "房间密码", &a.form.RoomPassword, "两端填写相同的密码", true, a.appearance())
						field(c, "设备名称", &a.form.Name, "房间内唯一，如 studio-desktop", false, a.appearance())
						field(c, "会话恢复超时", &a.form.Timeout, "10m", false, a.appearance())
					})
					separator(c, a.appearance())
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).Gap(6).Children(func() {
							kicker(c, "房间语音", a.appearance())
							label(c, "保存后，同一房间启用语音的设备会自动通话。", 12, muted(a.appearance()))
						})
						ui.Switch(c, &a.form.Voice).Label("启用房间语音")
					})
					field(c, "语音分组（可选）", &a.form.VoiceGroup, "留空使用当前房间", false, a.appearance())
					label(c, "凭据只保存在本机用户配置目录中，文件权限为 0600。", 11, muted(a.appearance()))
				case 1:
					ui.Row(c).FillWidth().Gap(30).AlignItems(ui.Start).Children(func() {
						ui.Column(c).Grow(1).Gap(17).Children(func() {
							kicker(c, "ICE 与候选网络", a.appearance())
							label(c, "STUN 服务器（每行一个）", 12, muted(a.appearance()))
							ui.TextArea(c, &a.form.STUN).FillWidth().Height(100).Padding(12).Background(sheet(a.appearance())).Radius(7).FontSize(13)
							field(c, "候选网络接口", &a.form.Interfaces, "留空自动选择；多个值用逗号分隔", false, a.appearance())
							field(c, "候选地址", &a.form.Addresses, "留空自动选择；多个值用逗号分隔", false, a.appearance())
							ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
								label(c, "端口映射", 12, muted(a.appearance()))
								ui.Spacer(c)
								ui.Select(c, &a.form.PortMapping, []string{"auto", "off"}).Width(140)
							})
							field(c, "中继设备（可选）", &a.form.RelayDevice, "留空自动选择", false, a.appearance())
							field(c, "中继接入顺序", &a.form.RelayOrder, "例如 tls_443, udp", false, a.appearance())
						})
						ui.Column(c).Grow(1).Gap(17).Children(func() {
							kicker(c, "TURN 中继", a.appearance())
							ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
								label(c, "凭据来源", 12, muted(a.appearance()))
								ui.Spacer(c)
								ui.Select(c, &a.form.TURNMode, []string{"worker", "manual"}).Width(140)
							})
							field(c, "凭据有效期", &a.form.TURNTTL, "6h", false, a.appearance())
							label(c, "TURN 地址（每行一个）", 12, muted(a.appearance()))
							ui.TextArea(c, &a.form.TURNURLs).FillWidth().Height(100).Padding(12).Background(sheet(a.appearance())).Radius(7).FontSize(13)
							field(c, "用户名", &a.form.TURNUsername, "手动模式需要", false, a.appearance())
							field(c, "凭据", &a.form.TURNCredential, "手动模式需要", true, a.appearance())
						})
					})
				case 2:
					a.appearancePicker(c)
					a.preferenceRow(c, "深色外观", "切换当前配色的浅色与深色版本。", &a.dark)
					a.preferenceRow(c, "减少动态效果", "停用面板展开、路径粒子和页面切换动画。", &a.reduceMotion)
					a.preferenceRow(c, "下次启动恢复连接", "恢复上次退出时正在运行的连接。", &a.resumeOnOpen)
					separator(c, a.appearance())
					kicker(c, "窗口与快捷键", a.appearance())
					infoLine(c, "关闭窗口", "收进托盘；托盘不可用时询问退出", a.appearance())
					infoLine(c, "打开窗口", "Ctrl / Cmd + Shift + Space", a.appearance())
					infoLine(c, "退出程序", "窗口内 Ctrl / Cmd + Q", a.appearance())
					infoLine(c, "收起面板 / 返回首页", "Esc", a.appearance())
					infoLine(c, "共享核心", a.snapshot.CoreVersion, a.appearance())
				case 3:
					kicker(c, "配置迁移", a.appearance())
					label(c, "可载入 CLI 配置、Android 备份和旧桌面备份。CLI 导出仅含启用服务；Android 备份保留停用服务。", 13, muted(a.appearance()))
					ui.Row(c).Gap(12).Children(func() {
						actionButton(c, iconFolder, "载入备份", true, a.appearance(), a.requestOpenConfig)
						actionButton(c, iconFile, "导出 CLI YAML", false, a.appearance(), func() {
							text, err := desktopConfigText(a.configText, true)
							if err != nil {
								a.setToast(err.Error())
								return
							}
							go a.saveDocument("导出 Hole 配置（仅启用服务）", "hole.yaml", text, "yaml")
						})
					})
					separator(c, a.appearance())
					ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).Gap(6).Children(func() {
							ui.Text(c, "Android 兼容备份").FontSize(18).FontWeight(600).TextColor(ink(a.appearance()))
							label(c, "默认不包含信令、房间与 TURN 凭据。", 12, muted(a.appearance()))
						})
						ui.Checkbox(c, &a.backupSecrets, "包含凭据")
					})
					actionButton(c, iconSave, "导出 Android 备份", true, a.appearance(), func() { go a.exportConfigBackup() })
					separator(c, a.appearance())
					kicker(c, "运行诊断", a.appearance())
					label(c, "导出核心运行状态和设备路径，便于排查连接问题。", 12, muted(a.appearance()))
					actionButton(c, iconFile, "导出运行快照", false, a.appearance(), func() { go a.exportSnapshot() })
				}
			})
		})
	})
}

func (a *desktopApp) preferenceRow(c *ui.Context, title, description string, value *bool) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).Gap(7).Children(func() {
			ui.Text(c, title).FontSize(19).FontWeight(650).TextColor(ink(a.appearance()))
			label(c, description, 12, muted(a.appearance()))
		})
		if ui.Switch(c, value).Label(title).Changed() {
			a.savePreferences()
		}
	})
	separator(c, a.appearance())
}

func (a *desktopApp) setVoiceEnabled(enabled bool) {
	if !a.canEditServices() {
		return
	}
	text, err := updateConfig(a.configText, map[string]any{"voice.enabled": enabled})
	if err == nil {
		_, err = startRequest(text)
	}
	if err != nil {
		a.setToast(err.Error())
		return
	}
	a.beginSave(text, nil)
}

func (a *desktopApp) visibleMappings() []core.MappingSnapshot {
	items := append([]core.MappingSnapshot(nil), a.snapshot.Mappings...)
	cfg, enabled, err := a.configuredView()
	if err != nil {
		return items
	}
	seen := map[string]bool{}
	for _, m := range items {
		seen[m.Role+"/"+m.ID] = true
	}
	present := map[string]bool{}
	for _, p := range cfg.Provide {
		present["provide/"+p.ID] = true
		if !seen["provide/"+p.ID] {
			items = append(items, core.MappingSnapshot{ID: p.ID, Role: "provide", Protocol: p.Service.Protocol, Endpoint: net.JoinHostPort(p.Service.Addr, fmt.Sprint(p.Service.Port)), State: "stopped"})
		}
	}
	for _, p := range cfg.Consume {
		present["consume/"+p.ID] = true
		if !seen["consume/"+p.ID] {
			items = append(items, core.MappingSnapshot{ID: p.ID, Role: "consume", Endpoint: net.JoinHostPort(p.Expose.Addr, fmt.Sprint(p.Expose.Port)), State: "stopped"})
		}
	}
	next := items[:0]
	for _, item := range items {
		if !present[item.Role+"/"+item.ID] {
			continue
		}
		if !enabled[item.Role+"/"+item.ID] {
			item.State = "disabled"
		}
		next = append(next, item)
	}
	return next
}

func (a *desktopApp) services(c *ui.Context) {
	mappings := a.visibleMappings()
	pageHead(c, "端口与服务", fmt.Sprintf("%d 个服务", len(mappings)), fmt.Sprintf("提供 %d · 访问 %d · %d 条会话", countRole(mappings, "provide"), countRole(mappings, "consume"), tcpSessions(a.snapshot)+udpSessions(a.snapshot)), a.appearance(), func() { actionButton(c, iconPlus, "添加服务", true, a.appearance(), a.newService) })
	ui.Row(c).FillWidth().Padding(0, 26, 16, 26).Gap(12).AlignItems(ui.Center).Children(func() {
		ui.TextInput(c, &a.servicesQuery).Grow(1).Background(sheet(a.appearance())).Radius(8).FontSize(14).Placeholder("搜索服务、地址或设备").Label("搜索服务")
		if a.servicesRole == "" {
			a.servicesRole = "全部角色"
		}
		ui.Select(c, &a.servicesRole, []string{"全部角色", "提供服务", "访问服务"}).Width(150).Label("服务角色筛选")
		if a.undoService != nil && a.configText == a.undoService.after {
			actionButton(c, iconBack, "撤销删除", false, a.appearance(), a.undoServiceRemoval).Disabled(a.configSaving)
		}
	})
	width, _ := c.Size()
	if a.serviceOpen && width < 1100 {
		a.serviceEditor(c)
		return
	}
	ui.Row(c).Grow(1).FillWidth().Padding(0, 26, 24, 26).Gap(18).Children(func() {
		ui.Scroll(c).Grow(1).FillHeight().Background(contentSurface(a.appearance())).Radius(12).Children(func() {
			ui.Column(c).FillWidth().Padding(22, 24).Gap(18).Children(func() {
				if len(mappings) == 0 {
					ui.Text(c, "添加第一条服务通道").FontSize(28).FontWeight(700).TextColor(ink(a.appearance()))
					label(c, "提供服务：将本机 TCP / UDP 端口分享给房间设备。", 14, muted(a.appearance()))
					label(c, "访问服务：填写对端服务 ID，并设置本机访问端口。", 14, muted(a.appearance()))
					actionButton(c, iconPlus, "添加服务", true, a.appearance(), a.newService)
				}
				matches := a.matchingServices(mappings)
				if len(mappings) > 0 && len(matches) == 0 {
					label(c, "没有匹配的服务", 14, muted(a.appearance()))
				}
				for _, m := range matches {
					m := m
					ui.Column(c.Key(m.Role + "/" + m.ID)).FillWidth().Gap(13).Children(func() {
						ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(10, 10).Radius(3).Background(identityColor(m.Role+"/"+m.ID, a.appearance()))
							ui.Text(c, m.ID).Grow(1).MinWidth(0).FontSize(21).FontWeight(700).TextColor(ink(a.appearance())).SingleLine()
							label(c, roleLabel(m.Role), 12, muted(a.appearance()))
							ui.Spacer(c)
							dot(c, stateColor(m.State, a.appearance()))
							label(c, mappingState(m.State), 12, muted(a.appearance()))
							enabled := m.State != "disabled"
							if ui.Switch(c, &enabled).Label("启停服务 " + m.ID).Disabled(a.configSaving).Changed() {
								a.toggleService(m)
							}
							iconButton(c, iconFile, "复制地址 "+m.ID, a.appearance(), func() { c.WriteClipboard(m.Endpoint); a.setToast("已复制 " + m.Endpoint) })
							iconButton(c, iconEdit, "编辑服务", a.appearance(), func() { a.editService(m) }).Disabled(a.configSaving)
							iconButton(c, iconTrash, "删除服务", a.appearance(), func() { a.removeService(m) }).Disabled(a.configSaving)
						})
						ui.Row(c).FillWidth().Gap(25).AlignItems(ui.Center).Children(func() {
							ui.Column(c).Grow(1).Gap(5).Children(func() {
								label(c, "本机端口", 10, muted(a.appearance()))
								ui.Text(c, m.Endpoint).FontSize(15).TextColor(ink(a.appearance()))
							})
							ui.Column(c).Grow(1).Gap(5).Children(func() {
								label(c, "协议与对端", 10, muted(a.appearance()))
								label(c, strings.ToUpper(valueOr(m.Protocol, "TCP / UDP"))+" · "+valueOr(m.Peer, "等待对端"), 13, ink(a.appearance()))
							})
							ui.Column(c).Gap(5).Children(func() {
								label(c, "传输 / 会话", 10, muted(a.appearance()))
								label(c, formatBytes(m.ReadBytes+m.WrittenBytes)+" · "+fmt.Sprint(m.TCPSessions+m.UDPSessions), 13, ink(a.appearance()))
							})
						})
						if m.Error != nil {
							a.problemNotice(c, explainFault(m.Error, "service"))
						} else if m.Listener != nil && m.Listener.Error != nil {
							a.problemNotice(c, explainFault(m.Listener.Error, "service"))
						}
						separator(c, a.appearance())
					})
				}
				if len(mappings) > 0 {
					ui.Row(c).FillWidth().Gap(16).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconNetwork).Size(18, 18).TextColor(muted(a.appearance()))
						label(c, "两端使用相同服务 ID 建立通道。保存后立即应用到当前连接。", 12, muted(a.appearance()))
					})
				}
			})
		})
		if a.serviceOpen {
			a.serviceEditor(c)
		}
	})
}

func countRole(items []core.MappingSnapshot, role string) int {
	n := 0
	for _, m := range items {
		if m.Role == role {
			n++
		}
	}
	return n
}

func (a *desktopApp) newService() {
	if !a.canEditServices() {
		return
	}
	a.service = serviceForm{Role: "provide", Protocol: "tcp", Host: "127.0.0.1"}
	a.serviceOpen = true
	a.serviceError = ""
}
func (a *desktopApp) editService(m core.MappingSnapshot) {
	if !a.canEditServices() {
		return
	}
	host, port, _ := net.SplitHostPort(m.Endpoint)
	a.service = serviceForm{OriginalID: m.ID, OriginalRole: m.Role, ID: m.ID, Role: m.Role, Protocol: valueOr(m.Protocol, "tcp"), Host: host, Port: port}
	a.serviceOpen = true
	a.serviceError = ""
}

func (a *desktopApp) serviceEditor(c *ui.Context) {
	motion := a.motion()
	panel := ui.Scroll(c.Key("service-editor")).FillHeight().Background(sheet(a.appearance()))
	width, _ := c.Size()
	if width < 1100 {
		panel.Grow(1).FillWidth()
	} else {
		panel.Width(360).Shrink(0)
	}
	panel.Transition(ui.ElementTransition{Animation: &motion, Enter: &ui.Motion{X: 25}, Exit: &ui.Motion{X: 25}}).Children(func() {
		ui.Column(c).FillWidth().Padding(20, 24).Gap(17).Disabled(a.configSaving).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, "编辑服务").FontSize(23).FontWeight(700).TextColor(ink(a.appearance()))
				ui.Spacer(c)
				iconButton(c, iconClose, "关闭编辑", a.appearance(), func() { a.serviceOpen = false })
			})
			field(c, "服务 ID", &a.service.ID, "例如 ssh、media", false, a.appearance())
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				label(c, "角色", 12, muted(a.appearance()))
				ui.Spacer(c)
				role := "提供服务"
				if a.service.Role == "consume" {
					role = "访问服务"
				}
				if ui.Select(c, &role, []string{"提供服务", "访问服务"}).Width(155).Changed() {
					a.service.Role = "provide"
					if role == "访问服务" {
						a.service.Role = "consume"
					}
				}
			})
			if a.service.Role == "provide" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
					label(c, "协议", 12, muted(a.appearance()))
					ui.Spacer(c)
					ui.Select(c, &a.service.Protocol, []string{"tcp", "udp"}).Width(155)
				})
			}
			field(c, "本机地址", &a.service.Host, "127.0.0.1 或 ::1", false, a.appearance())
			field(c, "本机端口", &a.service.Port, "1 — 65535", false, a.appearance())
			description := "将本机已有的服务分享给房间设备。"
			if a.service.Role == "consume" {
				description = "在本机开放访问端口，连接同 ID 的对端服务。"
			}
			label(c, description, 12, muted(a.appearance()))
			if a.serviceError != "" {
				label(c, a.serviceError, 13, dangerColor(a.appearance()))
			}
			actionButton(c, iconCheck, "保存并应用", true, a.appearance(), a.saveService)
		})
	})
}

func editServiceConfig(text string, form serviceForm, remove bool) (string, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return "", err
	}
	if doc == nil {
		return "", errors.New("请先配置连接信息")
	}
	var previous map[string]any
	if form.OriginalID != "" {
		items, _ := doc[form.OriginalRole].([]any)
		next := []any{}
		for _, item := range items {
			entry, ok := item.(map[string]any)
			if !ok || entry["id"] != form.OriginalID {
				next = append(next, item)
			} else {
				previous = entry
			}
		}
		doc[form.OriginalRole] = next
	}
	if !remove {
		if form.Role != "provide" && form.Role != "consume" {
			return "", errors.New("服务角色无效")
		}
		port, err := strconv.Atoi(strings.TrimSpace(form.Port))
		if err != nil || port < 1 || port > 65535 {
			return "", errors.New("端口必须在 1 到 65535 之间")
		}
		id, host := strings.TrimSpace(form.ID), strings.TrimSpace(form.Host)
		if id == "" || host == "" {
			return "", errors.New("请填写服务 ID 和本机地址")
		}
		if form.Role == "provide" && form.Protocol != "tcp" && form.Protocol != "udp" {
			return "", errors.New("服务协议无效")
		}
		items, _ := doc[form.Role].([]any)
		for _, item := range items {
			if entry, ok := item.(map[string]any); ok && entry["id"] == id {
				return "", errors.New("同一角色的服务 ID 不能重复")
			}
		}
		entry := map[string]any{"id": id}
		if previous != nil {
			if enabled, ok := previous["enabled"]; ok {
				entry["enabled"] = enabled
			}
		}
		endpoint := net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port))
		if form.Role == "provide" {
			entry["service"] = form.Protocol + "://" + endpoint
		} else {
			entry["expose"] = endpoint
		}
		doc[form.Role] = append(items, entry)
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return "", err
	}
	updated := string(b)
	if _, err = startRequest(updated); err != nil {
		return "", err
	}
	return updated, nil
}

func (a *desktopApp) saveService() {
	if !a.canEditServices() {
		return
	}
	text, err := editServiceConfig(a.configText, a.service, false)
	if err != nil {
		a.serviceError = err.Error()
		return
	}
	a.beginSave(text, func() { a.serviceOpen = false })
}

func (a *desktopApp) removeService(m core.MappingSnapshot) {
	if !a.canEditServices() {
		return
	}
	action := func() {
		if !a.canEditServices() {
			return
		}
		before := a.configText
		text, err := editServiceConfig(before, serviceForm{OriginalID: m.ID, OriginalRole: m.Role}, true)
		if err != nil {
			a.setToast(err.Error())
			return
		}
		a.beginSave(text, func() { a.undoService = &serviceUndo{before: before, after: text} })
	}
	if m.TCPSessions+m.UDPSessions > 0 {
		a.confirm("删除服务 "+m.ID, "此服务存在活动会话，删除会关闭这些会话。删除后可在服务页撤销。", action)
	} else {
		action()
	}
}
