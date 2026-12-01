package main

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

type boardCell struct {
	id, title      string
	row, col, span int
}

var boardCells = []boardCell{
	{"hero", "当前房间", 0, 0, 1}, {"map", "设备路径", 0, 1, 2},
	{"diagnostics", "传输与网络", 1, 0, 1}, {"voice", "房间语音", 1, 1, 1}, {"devices", "设备连接", 1, 2, 1},
	{"traffic", "实时流量", 2, 0, 1}, {"services", "服务通道", 2, 1, 1}, {"events", "最近事件", 2, 2, 1},
}

var topologyPositions = []ui.Point{{X: .77, Y: .23}, {X: .85, Y: .53}, {X: .66, Y: .81}, {X: .50, Y: .18}, {X: .52, Y: .80}, {X: .91, Y: .77}}

// The board uses bowel's proportions: a 400/330/330 column grid and a
// 318/150/218 row grid. The thin gaps are shared separators, not control outlines.
func boardBoxes(w, h float32, focus string) map[string]ui.Rect {
	cols, rows := [3]float32{400, 330, 330}, [3]float32{318, 150, 218}
	for _, cell := range boardCells {
		if cell.id != focus {
			continue
		}
		cols = [3]float32{190, 190, 190}
		if cell.span == 2 {
			cols = [3]float32{190, 435, 435}
		} else {
			cols[cell.col] = 680
		}
		switch cell.row {
		case 0:
			rows = [3]float32{530, 78, 78}
		case 1:
			rows = [3]float32{130, 478, 78}
		case 2:
			rows = [3]float32{130, 78, 478}
		}
	}
	scale := func(values [3]float32, total float32) [3]float32 {
		sum := values[0] + values[1] + values[2]
		for i := range values {
			values[i] = (total - 2) * values[i] / sum
		}
		return values
	}
	cw, rh := scale(cols, w), scale(rows, h)
	x, y := [3]float32{0, cw[0] + 1, cw[0] + cw[1] + 2}, [3]float32{0, rh[0] + 1, rh[0] + rh[1] + 2}
	boxes := map[string]ui.Rect{}
	for _, cell := range boardCells {
		width := cw[cell.col]
		if cell.span == 2 {
			width += cw[cell.col+1] + 1
		}
		boxes[cell.id] = ui.Rect{X: x[cell.col], Y: y[cell.row], W: width, H: rh[cell.row]}
	}
	return boxes
}

func (a *desktopApp) home(c *ui.Context) {
	board := ui.Box(c).Grow(1).FillWidth().Background(hair(a.dark)).Clip()
	bounds := board.LayoutBounds()
	w, h := bounds.W, bounds.H
	if w <= 0 || h <= 0 {
		w, h = c.Size()
		h -= 64
	}
	boxes := boardBoxes(w, h, a.boardFocus)
	board.Children(func() {
		for _, cell := range boardCells {
			cell := cell
			r := boxes[cell.id]
			motion := a.motion()
			box := ui.ButtonBase(c.Key("cell-"+cell.id)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).Clip().Background(paper(a.dark)).
				Transition(ui.ElementTransition{Animation: &motion, Position: true, Size: true, Colors: true})
			if box.Hovered() && a.boardFocus != cell.id {
				box.Background(paper(a.dark).Mix(ink(a.dark), .018))
			}
			box.OnClick(func() {
				if cell.id == "hero" {
					a.page = pageSettings
					return
				}
				if a.boardFocus == cell.id {
					return
				}
				a.boardFocus = cell.id
			})
			box.Children(func() {
				if a.boardFocus != "" && a.boardFocus != cell.id {
					a.compactCell(c, cell, r)
					return
				}
				content := ui.Column(c.Key("content-"+cell.id)).Absolute().Left(0).Top(0).Size(r.W, r.H)
				content.Children(func() {
					if a.boardFocus == cell.id {
						ui.Row(c).FillWidth().Padding(16, 24, 8, 24).Gap(12).AlignItems(ui.Center).Children(func() {
							kicker(c, cell.title, a.dark)
							ui.Spacer(c)
							iconButton(c, iconClose, "收起面板", a.dark, func() { a.boardFocus = "" })
						})
						switch cell.id {
						case "map":
							a.networkDiagram(c, true)
						case "diagnostics":
							a.diagnostics(c)
						case "voice":
							a.voice(c)
						case "devices":
							a.devices(c)
						case "traffic":
							a.trafficPanel(c, true)
						case "services":
							a.servicePanel(c, true)
						case "events":
							a.eventPanel(c, true)
						}
						return
					}
					switch cell.id {
					case "hero":
						a.hero(c, r.W, r.H)
					case "map":
						a.networkDiagram(c, false)
					case "diagnostics":
						a.networkSummary(c)
					case "voice":
						a.voiceSummary(c)
					case "devices":
						a.deviceSummary(c)
					case "traffic":
						a.trafficPanel(c, false)
					case "services":
						a.servicePanel(c, false)
					case "events":
						a.eventPanel(c, false)
					}
				})
			})
		}
	})
}
func (a *desktopApp) compactCell(c *ui.Context, cell boardCell, r ui.Rect) {
	if cell.id == "map" {
		ui.Column(c).Fill().Children(func() { a.networkDiagram(c, false) })
		return
	}
	ui.Column(c).Fill().Padding(16, 20).Gap(8).Children(func() {
		kicker(c, cell.title, a.dark)
		value := ""
		switch cell.id {
		case "hero":
			value = a.configIdentity().Room
		case "map":
			value = fmt.Sprintf("%d 条路径", len(a.snapshot.PeerTransports))
		case "diagnostics":
			value = natType(a.snapshot.Network.NAT.Type)
		case "voice":
			value = voiceStatus(a.snapshot.Voice.State)
		case "devices":
			value = fmt.Sprintf("%d 台设备", len(a.snapshot.PeerTransports))
		case "services":
			value = fmt.Sprintf("%d 个服务", len(a.visibleMappings()))
		case "traffic":
			value = formatBytes(uint64(a.latestRate().Received)) + "/s"
		case "events":
			value = fmt.Sprintf("%d 条事件", len(a.events))
		}
		ui.Text(c, valueOr(value, "尚未配置")).FontSize(16).FontWeight(650).TextColor(ink(a.dark)).SingleLine()
		if r.H > 150 {
			switch cell.id {
			case "hero":
				label(c, a.configIdentity().Name, 11, muted(a.dark))
				label(c, statusLabel(a.snapshot), 11, muted(a.dark))
			case "diagnostics":
				infoLine(c, "接口", a.snapshot.Network.Interface, a.dark)
				infoLine(c, "网络", a.snapshot.Network.Transport, a.dark)
				infoLine(c, "直连", fmt.Sprint(pathCount(a.snapshot, "direct")), a.dark)
				infoLine(c, "中继", fmt.Sprint(relayCount(a.snapshot)), a.dark)
				label(c, "ICE 自动协商路径", 11, muted(a.dark))
			case "voice":
				label(c, fmt.Sprintf("%d 位成员", len(a.snapshot.Voice.Members)), 11, muted(a.dark))
				for _, member := range a.snapshot.Voice.Members {
					ui.Row(c).FillWidth().Gap(6).Padding(6, 0).Children(func() {
						dot(c, stateColor(member.TransportState))
						ui.Text(c, member.DeviceName).FontSize(11).TextColor(ink(a.dark)).SingleLine()
					})
				}
				separator(c, a.dark)
				label(c, "48 kHz · 单声道", 11, muted(a.dark))
			case "devices":
				for i, p := range a.snapshot.PeerTransports {
					if i == 3 {
						break
					}
					label(c, p.PeerID, 11, ink(a.dark))
					label(c, fmt.Sprintf("%s · %d ms", pathLabel(p.PathType), p.RTTMS), 10, muted(a.dark))
				}
			case "services":
				for i, m := range a.visibleMappings() {
					if i == 4 {
						break
					}
					label(c, m.ID, 12, ink(a.dark))
					label(c, m.Endpoint, 10, muted(a.dark))
				}
			case "traffic":
				label(c, "↑ "+formatBytes(uint64(a.latestRate().Sent))+"/s", 12, ink(a.dark))
				a.trafficChart(c, false)
			case "events":
				for i := len(a.events) - 1; i >= max(0, len(a.events)-3); i-- {
					label(c, eventClock(a.events[i].Time), 10, muted(a.dark))
					label(c, eventTitle(a.events[i]), 11, ink(a.dark))
				}
			}
			ui.Spacer(c)
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				label(c, "展开", 11, muted(a.dark))
				ui.Icon(c, iconArrow).Size(14, 14).TextColor(muted(a.dark))
			})
		}
	})
}

func (a *desktopApp) hero(c *ui.Context, w, h float32) {
	identity := a.configIdentity()
	paddingY, paddingX, gap := float32(26), float32(28), float32(12)
	badge, heading, metric := float32(44), min(float32(52), w*.105), float32(44)
	if h < 340 {
		paddingY, paddingX, gap = 16, 20, 6
		badge, heading, metric = 34, min(float32(38), w*.10), 36
	}
	ui.Column(c).Fill().Padding(paddingY, paddingX).Gap(gap).Children(func() {
		kicker(c, "当前房间 · 私人网络", a.dark)
		ui.Row(c).FillWidth().Gap(13).AlignItems(ui.Center).Margin(0, 0, 2, 0).Children(func() {
			ui.Box(c).Size(badge, badge).Shrink(0).Center().Radius(badge / 2).Background(accent(a.dark).Mix(paper(a.dark), .85)).Children(func() { ui.Icon(c, iconMonitor).Size(badge*.57, badge*.57).TextColor(accent(a.dark)) })
			name := identity.Room
			if !a.snapshot.Configured {
				name = "连接你的设备"
			}
			ui.Text(c, name).Grow(1).FontSize(heading).FontWeight(750).LetterSpacing(-1.5).TextColor(ink(a.dark)).SingleLine()
		})
		ui.Row(c).FillWidth().Gap(7).AlignItems(ui.Center).Children(func() {
			ui.Text(c, valueOr(identity.Name, "本机")).FontSize(13).MaxWidthPercent(65).TextColor(ink(a.dark)).SingleLine()
			statusIndicator(c, connectionColor(a.snapshot, a.dark), connectionPending(a.snapshot), a.reduceMotion)
			label(c, signalLabel(a.snapshot.SignalState), 12, muted(a.dark))
		})
		if a.snapshot.Error != nil {
			ui.Text(c, a.snapshot.Error.Message).FillWidth().FontSize(12).TextColor(ui.Hex("#B66550")).SingleLine()
		} else if a.snapshot.Configured {
			ui.Text(c, fmt.Sprintf("%d 台设备 · %d 个服务 · %d 条会话", len(a.snapshot.PeerTransports), len(a.visibleMappings()), tcpSessions(a.snapshot)+udpSessions(a.snapshot))).FillWidth().FontSize(12).TextColor(muted(a.dark)).SingleLine()
		} else {
			ui.Text(c, "填写信令服务器和房间，让设备加入同一个网络。").FillWidth().FontSize(12).TextColor(muted(a.dark)).SingleLine()
		}
		ui.Spacer(c)
		peer := a.metricPeer()
		rate := a.latestRate()
		value, unit := bandwidthValue(rate.Sent + rate.Received)
		metricTitle := "本机实时带宽"
		metricColor := accent(a.dark)
		connecting := false
		if peer != nil {
			value, unit, metricTitle = fmt.Sprint(peer.RTTMS), "ms", peer.PeerID+" · 线路 RTT"
			metricColor = latencyColor(peer.RTTMS, a.dark)
			connecting = routePending(peer.State)
			if connecting {
				metricTitle = peer.PeerID + " · 正在连接"
			}
			if peer.RTTMS <= 0 {
				value = "—"
			}
		}
		ui.Row(c).FillWidth().Gap(18).AlignItems(ui.End).Children(func() {
			ui.Row(c).Gap(4).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, value).FontSize(metric).FontWeight(700).TextColor(metricColor).LetterSpacing(-1).ContentTransition(ui.ContentTransition{Morph: true})
				label(c, unit, 13, muted(a.dark))
			})
			ui.Column(c).Grow(1).Gap(6).Padding(0, 0, 5, 0).Children(func() {
				ui.Text(c, metricTitle).FontSize(10).TextColor(muted(a.dark)).SingleLine()
				if peer != nil {
					key := fmt.Sprintf("%s/%s/%d", peer.PeerID, peer.TransportID, peer.Generation)
					latencyBars(c, a.peerLatencies[key], a.dark, connecting, a.reduceMotion)
				} else {
					miniTrafficBars(c, a.history, a.dark)
				}
			})
		})
		ui.Row(c).Gap(9).Children(func() {
			actionButton(c, iconEdit, "连接配置", false, a.dark, func() { a.page = pageSettings })
		})
	})
}

func (a *desktopApp) networkSummary(c *ui.Context) {
	ui.Column(c).Fill().Padding(19, 28).Gap(9).Children(func() {
		kicker(c, "传输与网络", a.dark)
		ui.Text(c, "ICE 自动路径").FontSize(25).FontWeight(700).TextColor(ink(a.dark))
		label(c, fmt.Sprintf("%d 条直连 · %d 条中继 · %s", pathCount(a.snapshot, "direct"), relayCount(a.snapshot), natType(a.snapshot.Network.NAT.Type)), 12, muted(a.dark))
		ui.Spacer(c)
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconNetwork).Size(15, 15).TextColor(muted(a.dark))
			label(c, valueOr(a.snapshot.Network.Interface, "等待网络")+" · "+valueOr(a.snapshot.Network.Transport, "尚未连接"), 12, ink(a.dark))
			ui.Spacer(c)
			ui.Icon(c, iconArrow).Size(15, 15).TextColor(muted(a.dark))
		})
	})
}

func (a *desktopApp) voiceSummary(c *ui.Context) {
	ui.Column(c).Fill().Padding(19, 26).Gap(9).Children(func() {
		kicker(c, "房间语音", a.dark)
		ui.Row(c).Gap(9).AlignItems(ui.Center).Children(func() {
			ui.Text(c, voiceStatus(a.snapshot.Voice.State)).FontSize(25).FontWeight(700).TextColor(ink(a.dark))
			ui.Spacer(c)
			ui.Icon(c, iconMic).Size(22, 22).TextColor(accent(a.dark))
		})
		text := "在设置中启用，同一房间自动通话。"
		if a.snapshot.Voice.Enabled {
			text = fmt.Sprintf("%d 位成员 · 可选择麦克风与扬声器", len(a.snapshot.Voice.Members))
		}
		label(c, text, 12, muted(a.dark))
		ui.Spacer(c)
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			dot(c, stateColor(a.snapshot.Voice.State))
			label(c, "查看成员与音频控制", 12, ink(a.dark))
			ui.Spacer(c)
			ui.Icon(c, iconArrow).Size(15, 15).TextColor(muted(a.dark))
		})
	})
}

func (a *desktopApp) deviceSummary(c *ui.Context) {
	ui.Column(c).Fill().Padding(19, 26).Gap(9).Children(func() {
		kicker(c, "设备连接", a.dark)
		if len(a.snapshot.PeerTransports) == 0 {
			label(c, "等待同一房间的设备", 16, ink(a.dark))
			label(c, "使用相同服务器、房间号和密码加入。", 12, muted(a.dark))
			return
		}
		for i, p := range a.snapshot.PeerTransports {
			if i == 3 {
				break
			}
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(7, 7).Radius(2).Background(pathColor(i))
				ui.Text(c, p.PeerID).Grow(1).FontSize(12).FontWeight(600).TextColor(ink(a.dark)).SingleLine()
				label(c, fmt.Sprintf("%d ms", p.RTTMS), 11, muted(a.dark))
			})
		}
		ui.Spacer(c)
		label(c, "选择设备查看传输与打洞过程", 10, muted(a.dark))
	})
}

func (a *desktopApp) trafficPanel(c *ui.Context, expanded bool) {
	rate := a.latestRate()
	ui.Column(c).Grow(1).FillWidth().Padding(19, 28).Gap(11).Children(func() {
		if !expanded {
			kicker(c, "实时流量", a.dark)
		}
		ui.Row(c).Gap(13).AlignItems(ui.Baseline).Children(func() {
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconDown).Size(24, 24).TextColor(ink(a.dark))
				ui.Text(c, formatBytes(uint64(rate.Received))).FontSize(27).FontWeight(700).LetterSpacing(-.7).TextColor(ink(a.dark))
				label(c, "/s", 12, muted(a.dark))
			})
			ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconUp).Size(16, 16).TextColor(ink(a.dark))
				ui.Text(c, formatBytes(uint64(rate.Sent))+"/s").FontSize(14).FontWeight(600).TextColor(ink(a.dark))
			})
		})
		a.trafficChart(c, expanded)
		ui.Row(c).FillWidth().Gap(7).Children(func() {
			label(c, "累计 ↓ "+formatBytes(sumReceived(a.snapshot))+" · ↑ "+formatBytes(sumSent(a.snapshot)), 10, muted(a.dark))
			ui.Spacer(c)
			label(c, "最近 90 秒", 10, muted(a.dark))
		})
		if expanded {
			separator(c, a.dark)
			ui.Row(c).Gap(24).Children(func() {
				label(c, fmt.Sprintf("TCP %d 条会话", tcpSessions(a.snapshot)), 12, ink(a.dark))
				label(c, fmt.Sprintf("UDP %d 条会话", udpSessions(a.snapshot)), 12, ink(a.dark))
				label(c, "速率由核心传输计数采样", 11, muted(a.dark))
			})
		} else {
			ui.Spacer(c)
		}
	})
}

func (a *desktopApp) trafficChart(c *ui.Context, expanded bool) {
	chart := ui.Box(c).FillWidth().Height(82)
	if expanded {
		chart.Grow(1).MinHeight(120)
	}
	hist := append([]trafficSample(nil), a.history...)
	sampleAt := a.sampleTime
	dark, reduceMotion := a.dark, a.reduceMotion
	chart.Draw(func(p *ui.Painter, r ui.Rect) {
		peak := float64(1)
		for _, s := range hist {
			peak = max(peak, s.Sent+s.Received)
		}
		gap := float32(1.5)
		bw := r.W / 90
		for i := 0; i < 90; i++ {
			x := r.X + float32(i)*bw
			p.Fill(ui.Rect{X: x, Y: r.Y + r.H - 1, W: max(1, bw-gap), H: 1}, hair(dark), 0)
			idx := i - (90 - len(hist))
			if idx < 0 {
				continue
			}
			s := hist[idx]
			progress := float32(1)
			if idx == len(hist)-1 && !sampleAt.IsZero() && !reduceMotion {
				progress = min(1, float32(p.Now().Sub(sampleAt).Seconds()/.3))
				if progress < 1 {
					p.AnimationFrameRate(30)
				}
			}
			up, down := float32(s.Sent/peak)*(r.H-4)*progress, float32(s.Received/peak)*(r.H-4)*progress
			p.Fill(ui.Rect{X: x, Y: r.Y + r.H - up, W: max(1, bw-gap), H: up}, pathColor(1), 0)
			p.Fill(ui.Rect{X: x, Y: r.Y + r.H - up - down, W: max(1, bw-gap), H: down}, pathColor(0), 0)
		}
	})
}

func latencyBars(c *ui.Context, history []int64, dark, connecting, reduced bool) {
	history = append([]int64(nil), history...)
	ui.Box(c).Size(96, 22).Draw(func(p *ui.Painter, r ui.Rect) {
		start := max(0, len(history)-10)
		if connecting && !reduced && len(history) == 0 {
			period := int64(1400 * time.Millisecond)
			phase := float64(p.Now().UnixNano()%period) / float64(period)
			for i := 0; i < 10; i++ {
				wave := float32(.5 + .5*math.Sin(float64(i)*.75-phase*2*math.Pi))
				h := 3 + wave*17
				p.Fill(ui.Rect{X: r.X + float32(i)*9.6, Y: r.Y + r.H - h, W: 6, H: h}, accent(dark).Alpha(.45+wave*.55), 0)
			}
			p.AnimationFrameRate(30)
			return
		}
		peak := int64(1)
		for _, v := range history[start:] {
			peak = max(peak, v)
		}
		for i := 0; i < 10; i++ {
			h := float32(2)
			if start+i < len(history) {
				h = 4 + float32(history[start+i])/float32(peak)*18
			}
			color := muted(dark)
			if start+i < len(history) {
				color = latencyColor(history[start+i], dark)
			}
			p.Fill(ui.Rect{X: r.X + float32(i)*9.6, Y: r.Y + r.H - h, W: 6, H: h}, color, 0)
		}
		if connecting && !reduced {
			period := int64(1400 * time.Millisecond)
			phase := float32(float64(p.Now().UnixNano()%period) / float64(period))
			color := accent(dark)
			if len(history) > 0 {
				color = latencyColor(history[len(history)-1], dark)
			}
			p.Fill(ui.Rect{X: r.X + phase*(r.W-2), Y: r.Y, W: 2, H: r.H}, color.Alpha(.42), 0)
			p.AnimationFrameRate(30)
		}
	})
}

func miniTrafficBars(c *ui.Context, history []trafficSample, dark bool) {
	ui.Box(c).Size(96, 22).Draw(func(p *ui.Painter, r ui.Rect) {
		start := max(0, len(history)-20)
		peak := float64(1)
		for _, s := range history[start:] {
			peak = max(peak, s.Sent+s.Received)
		}
		for i := 0; i < 20; i++ {
			h := float32(1)
			if start+i < len(history) {
				s := history[start+i]
				h = max(1, float32((s.Sent+s.Received)/peak)*22)
			}
			p.Fill(ui.Rect{X: r.X + float32(i)*4.8, Y: r.Y + r.H - h, W: 3, H: h}, muted(dark), 0)
		}
	})
}

func (a *desktopApp) servicePanel(c *ui.Context, expanded bool) {
	mappings := a.visibleMappings()
	ui.Column(c).Grow(1).FillWidth().Padding(19, 26).Gap(9).Children(func() {
		if !expanded {
			kicker(c, "服务通道", a.dark)
		}
		if len(mappings) == 0 {
			label(c, "尚未添加服务", 17, ink(a.dark))
			label(c, "分享本机端口，或访问其他设备的服务。", 12, muted(a.dark))
			ui.Spacer(c)
			actionButton(c, iconPlus, "添加服务", false, a.dark, func() { a.page = pageServices; a.newService() })
			return
		}
		limit := 4
		if expanded {
			limit = 12
		}
		for i, m := range mappings {
			if i == limit {
				break
			}
			ui.Row(c).FillWidth().Height(26).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(2).Background(pathColor(i))
				ui.Text(c, m.ID).Grow(1).FontSize(12).FontWeight(600).TextColor(ink(a.dark)).SingleLine()
				label(c, strings.ToUpper(valueOr(m.Protocol, "TCP/UDP")), 10, muted(a.dark))
				ui.Text(c, formatBytes(m.ReadBytes+m.WrittenBytes)).Width(60).FontSize(11).TextColor(ink(a.dark))
			})
			if expanded {
				label(c, roleLabel(m.Role)+" · "+m.Endpoint+" · "+mappingState(m.State), 11, muted(a.dark))
				separator(c, a.dark)
			}
		}
		ui.Spacer(c)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			label(c, fmt.Sprintf("%d 个服务 · %d 个可用", len(mappings), activeMappings(a.snapshot)), 10, muted(a.dark))
			ui.Spacer(c)
			actionButton(c, nil, "管理服务", false, a.dark, func() { a.page = pageServices })
		})
	})
}

func (a *desktopApp) eventPanel(c *ui.Context, expanded bool) {
	ui.Column(c).Grow(1).FillWidth().Padding(19, 26).Gap(10).Children(func() {
		if !expanded {
			kicker(c, "最近事件", a.dark)
		}
		if len(a.events) == 0 {
			label(c, "等待连接事件", 17, ink(a.dark))
			label(c, "启动连接后，房间、服务和路径变化会显示在这里。", 12, muted(a.dark))
			return
		}
		limit := 4
		if expanded {
			limit = 12
		}
		for i := len(a.events) - 1; i >= max(0, len(a.events)-limit); i-- {
			a.eventRow(c, a.events[i], expanded)
		}
		ui.Spacer(c)
		if expanded {
			actionButton(c, iconFile, "打开完整日志", false, a.dark, func() { a.page = pageLogs })
		}
	})
}

func (a *desktopApp) eventRow(c *ui.Context, e core.Event, expanded bool) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, eventClock(e.Time)).Width(52).FontSize(10).TextColor(muted(a.dark)).NoWrap()
		col := ink(a.dark)
		if e.Error != nil {
			col = ui.Hex("#B66550")
		}
		ui.Text(c, eventTitle(e)).Grow(1).FontSize(12).TextColor(col).SingleLine()
		if expanded {
			label(c, e.Kind, 10, muted(a.dark))
		}
	})
}
