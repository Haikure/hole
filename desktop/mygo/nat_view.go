package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func natBusy(state string) bool {
	return state == "queued" || state == "probing" || state == "running"
}

func natColor(tone string, look appearance) ui.Color {
	switch tone {
	case "green":
		return successColor(look)
	case "blue":
		return pathColor(0, look)
	case "yellow":
		return warningColor(look)
	case "red":
		return dangerColor(look)
	default:
		return muted(look)
	}
}

func natIcon(name string) *ui.SVG {
	switch name {
	case "mapping", "映射与过滤":
		return iconMapping
	case "shield":
		return iconShield
	case "trend", "端口特征":
		return iconTrend
	case "steps":
		return iconSteps
	case "samples", "检测记录":
		return iconFile
	case "network", "检测时的网络":
		return iconNetwork
	case "STUN 服务明细":
		return iconServer
	default:
		return iconNAT
	}
}

func natStatusIcon(c *ui.Context, color ui.Color, busy, reduced bool, size float32) {
	ui.Box(c).Size(size, size).Shrink(0).Draw(func(p *ui.Painter, r ui.Rect) {
		center := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		diagramDisc(p, center, size/2, color.Alpha(.1))
		p.Icon(iconNAT, ui.Rect{X: r.X + size*.22, Y: r.Y + size*.22, W: size * .56, H: size * .56}, color)
		if busy && !reduced {
			phase := float32(p.Now().UnixMilli()%1600) / 1600
			diagramRing(p, center, size/2-1, 2, phase, phase+.25, color)
			p.AnimationFrameRate(30)
		}
	})
}

func (a *desktopApp) natDetails(c *ui.Context) {
	d, look := a.snapshot.NATDiagnostic, a.appearance()
	busy, reduced := natBusy(d.State), a.reduceMotion
	color := natColor(d.Tone, look)
	if busy {
		c.After(time.Second)
	}
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 24, 24, 24).Gap(18).Children(func() {
			a.problemNotice(c, connectionProblem(a.snapshot))
			ui.Column(c).FillWidth().Padding(20).Gap(13).Radius(12).Background(sheet(look).Mix(color, .045)).Children(func() {
				ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
					natStatusIcon(c, color, busy, reduced, 42)
					label(c, valueOr(d.Badge, "待检测"), 13, color)
					ui.Spacer(c)
					if busy {
						actionButton(c, iconClose, "取消检测", false, look, func() { go a.cancelNAT() })
					} else {
						actionButton(c, iconNAT, "开始 NAT 检测", true, look, func() { go a.startNAT() })
					}
				})
				ui.Text(c, diagnosticTitle(d)).FillWidth().FontSize(27).FontWeight(700).TextColor(color)
				ui.Text(c, diagnosticSummary(d)).FillWidth().FontSize(13).TextColor(ink(look))
				if busy {
					ui.Box(c).Label("NAT 检测进度").FillWidth().Height(4).Draw(func(p *ui.Painter, r ui.Rect) {
						p.Fill(r, color.Alpha(.13), 2)
						if !reduced {
							phase := float32(p.Now().UnixMilli()%1600) / 1600
							p.Fill(ui.Rect{X: r.X + phase*r.W*.7, Y: r.Y, W: r.W * .3, H: r.H}, color, 2)
							p.AnimationFrameRate(30)
						}
					})
					elapsed := "正在采集网络证据…"
					if started, err := time.Parse(time.RFC3339Nano, d.StartedAt); err == nil {
						elapsed = fmt.Sprintf("已用 %.0f 秒 · 等待实际探测响应", max(0, c.Now().Sub(started).Seconds()))
					}
					label(c, elapsed, 12, muted(look))
				}
			})
			if len(d.Highlights) > 0 {
				grid := ui.Column(c).Grid().FillWidth().Gap(10)
				columns := 2
				if grid.LayoutBounds().W >= 640 {
					columns = 3
				}
				grid.Columns(columns).Children(func() {
					for _, tile := range d.Highlights {
						ui.Column(c.Key(tile.Icon)).Label("NAT 概览 " + tile.Label).FillWidth().Padding(15).Gap(8).Radius(10).Background(sheet(look)).Children(func() {
							ui.Icon(c, natIcon(tile.Icon)).Size(23, 23).TextColor(color)
							label(c, tile.Label, 12, muted(look))
							ui.Text(c, tile.Value).FillWidth().FontSize(16).FontWeight(650).TextColor(ink(look))
						})
					}
				})
			}
			for _, section := range d.Sections {
				ui.Column(c).FillWidth().Gap(10).Children(func() {
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, natIcon(section.Title)).Size(18, 18).TextColor(color)
						kicker(c, section.Title, look)
					})
					ui.Column(c).FillWidth().Padding(16).Gap(10).Radius(10).Background(sheet(look)).Children(func() {
						for i, field := range section.Fields {
							if i > 0 {
								separator(c, look)
							}
							label(c, field.Label, 12, color)
							ui.Text(c, valueOr(field.Value, "未知 / 尚未确认")).FillWidth().FontSize(14).TextColor(ink(look))
							if field.Detail != "" {
								ui.Text(c, field.Detail).FillWidth().FontSize(12).TextColor(muted(look))
							}
						}
					})
				})
			}
			if valueOr(d.State, "idle") == "idle" {
				ui.Text(c, "检测映射与过滤行为、端口规律及采样证据，无需加入房间。").FillWidth().FontSize(13).TextColor(muted(look))
			}
			kicker(c, "当前本机网络", look)
			infoLine(c, "网络接口", a.snapshot.Network.Interface, look)
			infoLine(c, "连接类型", a.snapshot.Network.Transport, look)
			infoLine(c, "本机地址", strings.Join(a.snapshot.Network.Addresses, " · "), look)
			infoLine(c, "当前 NAT", natType(a.snapshot.Network.NAT.Type), look)
			infoLine(c, "网络变化 / 重连", fmt.Sprintf("%d / %d", a.snapshot.NetworkChanges, a.snapshot.Reconnects), look)
			actionButton(c, iconRefresh, "重新协商设备路径", false, look, func() { go a.renominate() })
		})
	})
}
