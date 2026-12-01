package main

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

func (a *desktopApp) detailPage(c *ui.Context, id string) {
	ui.Row(c).FillWidth().Padding(12, 26).Children(func() {
		actionButton(c, iconBack, "返回连接", false, a.appearance(), func() { a.page = pageHome })
		ui.Spacer(c)
	})
	switch id {
	case "devices":
		a.devices(c)
	case "diagnostics":
		a.diagnostics(c)
	case "voice":
		a.voice(c)
	}
}

func (a *desktopApp) devices(c *ui.Context) {
	ui.Column(c).Grow(1).FillWidth().Padding(4, 26, 22, 26).Gap(14).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, fmt.Sprintf("%d 台设备", len(a.snapshot.PeerTransports))).FontSize(30).FontWeight(700).TextColor(ink(a.appearance()))
			ui.Spacer(c)
			actionButton(c, iconRefresh, "重新协商路径", false, a.appearance(), func() { go a.renominate() })
		})
		if len(a.snapshot.PeerTransports) == 0 {
			label(c, "请在其他设备填写相同的服务器、房间号和密码。", 13, muted(a.appearance()))
			infoLine(c, "本机", a.configIdentity().Name, a.appearance())
			infoLine(c, "房间", a.configIdentity().Room, a.appearance())
			actionButton(c, iconSettings, "检查连接配置", true, a.appearance(), func() { a.page = pageSettings })
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(15).Children(func() {
				for _, p := range a.snapshot.PeerTransports {
					p := p
					ui.Column(c.Key(p.TransportID)).FillWidth().Gap(7).Children(func() {
						ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
							ui.Box(c).Size(8, 8).Radius(2).Background(identityColor(p.PeerID, a.appearance()))
							ui.Text(c, p.PeerID).Grow(1).FontSize(18).FontWeight(650).TextColor(ink(a.appearance())).SingleLine()
							label(c, pathLabel(p.PathType), 12, muted(a.appearance()))
							label(c, fmt.Sprintf("%d ms", p.RTTMS), 16, ink(a.appearance()))
							actionButton(c, iconArrow, "打洞过程", false, a.appearance(), func() { a.openPunch(p.TransportID) })
						})
						label(c, fmt.Sprintf("%s · %d 条通道 · ↑ %s · ↓ %s", valueOr(p.Profile, p.State), p.ActiveChannels, formatBytes(p.BytesSent), formatBytes(p.BytesReceived)), 12, muted(a.appearance()))
						ui.Row(c).FillWidth().Gap(24).Children(func() {
							ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
								infoLine(c, "本机候选", fmt.Sprintf("%d 个 · %s", p.LocalCandidates, valueOr(p.LocalAddress, "等待选择")), a.appearance())
								infoLine(c, "对端候选", fmt.Sprintf("%d 个 · %s", p.RemoteCandidates, valueOr(p.RemoteAddress, "等待选择")), a.appearance())
							})
							ui.Column(c).Grow(1).Basis(0).MinWidth(0).Children(func() {
								infoLine(c, "地址族", strings.ToUpper(valueOr(p.AddressFamily, "—")), a.appearance())
								infoLine(c, "重试 / 丢弃", fmt.Sprintf("%d / %d", p.RetryCount, p.DroppedDatagrams), a.appearance())
							})
						})
						if p.Error != nil {
							a.problemNotice(c, explainFault(p.Error, "peer"))
						}
						separator(c, a.appearance())
					})
				}
			})
		})
	})
}

func (a *desktopApp) diagnostics(c *ui.Context) {
	d := a.snapshot.NATDiagnostic
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 26, 24, 26).Gap(13).Children(func() {
			a.problemNotice(c, connectionProblem(a.snapshot))
			ui.Row(c).FillWidth().Gap(18).AlignItems(ui.Center).Children(func() {
				ui.Text(c, diagnosticTitle(d)).Grow(1).FontSize(29).FontWeight(700).TextColor(ink(a.appearance()))
				if d.State == "queued" || d.State == "running" || d.State == "probing" {
					actionButton(c, iconClose, "取消检测", true, a.appearance(), func() { go a.cancelNAT() })
				} else {
					actionButton(c, iconNetwork, "开始 NAT 检测", true, a.appearance(), func() { go a.startNAT() })
				}
			})
			label(c, diagnosticSummary(d), 12, muted(a.appearance()))
			separator(c, a.appearance())
			ui.Row(c).FillWidth().Gap(32).Children(func() {
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					kicker(c, "探测结果", a.appearance())
					infoLine(c, "NAT 类型", natType(d.Result.Type), a.appearance())
					infoLine(c, "映射行为", d.Result.MappingBehavior, a.appearance())
					infoLine(c, "过滤行为", d.Result.FilteringBehavior, a.appearance())
					infoLine(c, "公网地址", d.Result.PublicIP, a.appearance())
					infoLine(c, "端口预测", d.Result.Predictability, a.appearance())
					infoLine(c, "采样数", fmt.Sprint(d.Result.Samples), a.appearance())
					infoLine(c, "完成时间", d.FinishedAt, a.appearance())
				})
				ui.Column(c).Grow(1).Gap(2).Children(func() {
					kicker(c, "本机网络", a.appearance())
					infoLine(c, "网络接口", a.snapshot.Network.Interface, a.appearance())
					infoLine(c, "连接类型", a.snapshot.Network.Transport, a.appearance())
					infoLine(c, "本机地址", strings.Join(a.snapshot.Network.Addresses, " · "), a.appearance())
					infoLine(c, "当前 NAT", natType(a.snapshot.Network.NAT.Type), a.appearance())
					infoLine(c, "网络变化", fmt.Sprint(a.snapshot.NetworkChanges), a.appearance())
					infoLine(c, "重新连接", fmt.Sprint(a.snapshot.Reconnects), a.appearance())
					infoLine(c, "丢弃事件", fmt.Sprint(a.snapshot.EventsDropped), a.appearance())
				})
			})
			if d.Result.Reason != "" {
				label(c, d.Result.Reason, 12, muted(a.appearance()))
			}
			actionButton(c, iconRefresh, "重新协商设备路径", false, a.appearance(), func() { go a.renominate() })
		})
	})
}

func (a *desktopApp) voice(c *ui.Context) {
	audio := a.currentAudio()
	ui.Column(c).Grow(1).FillWidth().Padding(4, 26, 24, 26).Gap(14).Children(func() {
		ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconMic).Size(30, 30).TextColor(accent(a.appearance()))
			ui.Text(c, voiceStatus(a.snapshot.Voice.State)).FontSize(30).FontWeight(700).TextColor(ink(a.appearance()))
			ui.Spacer(c)
			title := "启用语音"
			if a.snapshot.Voice.Enabled {
				title = "关闭语音"
			}
			actionButton(c, iconPower, title, false, a.appearance(), func() { a.setVoiceEnabled(!a.snapshot.Voice.Enabled) })
		})
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(14).Children(func() {
				label(c, voiceIntro(a.snapshot), 12, muted(a.appearance()))
				status := "麦克风与扬声器尚未打开"
				if audio != nil {
					status = audio.Status()
				}
				if a.preview {
					status = "界面预览 · 未打开真实音频设备"
				}
				if a.voiceError != "" {
					status = a.voiceError
				}
				label(c, status, 12, ink(a.appearance()))
				ui.Row(c).FillWidth().Gap(14).Children(func() {
					a.voiceDeviceSelect(c, true)
					a.voiceDeviceSelect(c, false)
				})
				if a.audioDevicesLoading {
					label(c, "正在读取音频设备…", 12, muted(a.appearance()))
				} else if a.audioDevicesError != "" {
					label(c, a.audioDevicesError, 13, dangerColor(a.appearance()))
				}
				ui.Row(c).Gap(10).Children(func() {
					if audio != nil {
						title, icon := "静音麦克风", iconMic
						if audio.Muted() {
							title, icon = "恢复麦克风", iconMuted
						}
						actionButton(c, icon, title, true, a.appearance(), func() { go a.toggleMute() })
					}
					actionButton(c, iconRefresh, "重新打开音频", false, a.appearance(), func() { go a.restartAudio() })
					actionButton(c, iconRefresh, "刷新设备", false, a.appearance(), a.refreshAudioDevices).Disabled(a.audioDevicesLoading || a.preview)
				})
				separator(c, a.appearance())
				kicker(c, fmt.Sprintf("房间成员 · %d", len(a.snapshot.Voice.Members)), a.appearance())
				if len(a.snapshot.Voice.Members) == 0 {
					label(c, "同一房间的设备启用语音后会出现在这里。", 13, muted(a.appearance()))
				}
				for _, member := range a.snapshot.Voice.Members {
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Padding(8, 0).Children(func() {
						ui.Icon(c, iconMonitor).Size(23, 23).TextColor(muted(a.appearance()))
						ui.Text(c, member.DeviceName).Grow(1).FontSize(15).FontWeight(600).TextColor(ink(a.appearance()))
						if member.Local {
							label(c, "本机", 11, muted(a.appearance()))
						}
						dot(c, stateColor(member.TransportState, a.appearance()))
						label(c, voiceStatus(member.MediaState), 12, muted(a.appearance()))
					})
				}
			})
		})
		label(c, fmt.Sprintf("48 kHz · 单声道 PCM · 采集 %d 帧 · 混音 %d 帧", a.snapshot.Voice.CapturedFrames, a.snapshot.Voice.MixedFrames), 11, muted(a.appearance()))
	})
}

func (a *desktopApp) logs(c *ui.Context) {
	pageHead(c, "运行日志", fmt.Sprintf("%d 条事件", len(a.events)), "最近 200 条结构化事件", a.appearance(), func() {
		actionButton(c, iconFile, "导出日志", false, a.appearance(), func() {
			b, _ := json.MarshalIndent(a.events, "", "  ")
			go a.saveDocument("导出事件日志", "hole-events.json", string(b), "json")
		})
		actionButton(c, iconClose, "清空", false, a.appearance(), func() { a.events = nil })
	})
	ui.Row(c).FillWidth().Padding(0, 26, 18, 26).Gap(10).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, iconSearch).Size(17, 17).TextColor(muted(a.appearance()))
		ui.TextInput(c, &a.eventsQuery).Grow(1).Placeholder("搜索设备、服务或事件").Background(sheet(a.appearance())).Radius(8).FontSize(13)
	})
	separator(c, a.appearance())
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(16, 26).Gap(16).Children(func() {
			if len(a.events) == 0 {
				label(c, "启动连接后，这里会记录房间、服务、语音和路径变化。", 14, muted(a.appearance()))
			}
			query := strings.ToLower(strings.TrimSpace(a.eventsQuery))
			found := 0
			for i := len(a.events) - 1; i >= 0; i-- {
				e := a.events[i]
				if query != "" && !strings.Contains(strings.ToLower(eventTitle(e)+" "+e.Kind+" "+e.Peer+" "+e.MappingID), query) {
					continue
				}
				found++
				a.eventRow(c, e, true)
				separator(c, a.appearance())
			}
			if found == 0 && query != "" {
				label(c, "没有匹配的事件", 14, muted(a.appearance()))
			}
		})
	})
}

func (a *desktopApp) punchPage(c *ui.Context) {
	a.pollPunch(c)
	pageHead(c, "打洞过程", valueOr(a.punch.PeerID, "设备路径"), fmt.Sprintf("%d 条事件", len(a.punch.Events)), a.appearance(), func() {
		actionButton(c, iconBack, "返回设备", false, a.appearance(), func() { a.page = pageHome; a.boardFocus = "devices" })
		actionButton(c, iconFile, "导出记录", true, a.appearance(), func() { go a.exportPunch() })
	})
	ui.Row(c).FillWidth().Padding(0, 26, 16, 26).Gap(24).Children(func() {
		label(c, valueOr(a.punch.TransportID, "等待传输"), 12, muted(a.appearance()))
		label(c, fmt.Sprintf("丢弃 %d · 淘汰 %d", a.punch.EventsDropped, a.punch.EventsEvicted), 12, muted(a.appearance()))
		ui.Spacer(c)
		actionButton(c, iconRefresh, "刷新", false, a.appearance(), func() { a.refreshPunch() })
	})
	separator(c, a.appearance())
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(18, 26).Gap(12).Children(func() {
			a.punchActivityCard(c)
			label(c, "事件记录 · 最新在前", 12, muted(a.appearance()))
			if len(a.punch.Events) == 0 {
				label(c, "此传输尚无打洞记录。连接建立后可查看候选交换、UDP 校验与路径选择。", 13, muted(a.appearance()))
			}
			for i := len(a.punch.Events) - 1; i >= max(0, len(a.punch.Events)-150); i-- {
				e := a.punch.Events[i]
				ui.Row(c).FillWidth().Gap(15).AlignItems(ui.Start).Children(func() {
					label(c, eventClock(e.Time), 11, muted(a.appearance()))
					dot(c, stateColor(e.Result, a.appearance()))
					ui.Column(c).Grow(1).Gap(5).Children(func() {
						ui.Text(c, e.Title).FontSize(14).FontWeight(600).TextColor(ink(a.appearance()))
						label(c, valueOr(e.Detail, e.Stage), 12, muted(a.appearance()))
					})
					label(c, fmt.Sprintf("%d ms", e.ElapsedMS), 11, muted(a.appearance()))
				})
				separator(c, a.appearance())
			}
		})
	})
}
