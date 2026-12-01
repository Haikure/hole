package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

func palette(dark bool, light, night string) ui.Color {
	if dark {
		return ui.Hex(night)
	}
	return ui.Hex(light)
}

func latencyColor(rtt int64, dark bool) ui.Color {
	switch latencyBandFor(rtt) {
	case latencyLow:
		return palette(dark, "#4D8054", "#91C98D")
	case latencyMedium:
		return palette(dark, "#A17324", "#E8BE68")
	case latencyHigh:
		return palette(dark, "#B4514B", "#E78A80")
	default:
		return muted(dark)
	}
}

func paper(dark bool) ui.Color  { return palette(dark, "#F6F5F1", "#20211F") }
func sheet(dark bool) ui.Color  { return palette(dark, "#EEEEE8", "#2B2C29") }
func hair(dark bool) ui.Color   { return palette(dark, "#DDDED6", "#3C3D38") }
func ink(dark bool) ui.Color    { return palette(dark, "#20221E", "#F0F0E8") }
func muted(dark bool) ui.Color  { return palette(dark, "#888B80", "#A5A79C") }
func accent(dark bool) ui.Color { return palette(dark, "#71639E", "#BAA9DC") }
func pathColor(i int) ui.Color {
	return ui.Hex([]string{"#6783AE", "#B57C6C", "#8F78B0", "#448D91"}[i%4])
}

func theme(dark bool) *ui.Theme {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
	}
	t.Background, t.Surface = paper(dark), sheet(dark)
	t.SurfaceHover = palette(dark, "#E5E5DD", "#383A34")
	t.SurfacePressed = palette(dark, "#D8D9CF", "#44463E")
	t.Border, t.Text, t.TextMuted = ui.Transparent, ink(dark), muted(dark)
	t.Accent, t.AccentHover, t.AccentPressed = accent(dark), ui.Hex("#8979B4"), ui.Hex("#61538C")
	t.AccentText = palette(dark, "#FFFFFF", "#24221F")
	t.Success, t.Warning, t.Danger = ui.Hex("#5D877C"), ui.Hex("#AA854B"), ui.Hex("#B66550")
	t.Radius = 8
	return t
}

func (a *desktopApp) motion() ui.Animation {
	duration := 420 * time.Millisecond
	if a.reduceMotion {
		duration = time.Nanosecond
	}
	return ui.Animation{Duration: duration, Ease: ui.EaseOut}
}

func connectionPending(s core.Snapshot) bool {
	if !s.RunRequested {
		return false
	}
	switch s.EngineState {
	case "starting", "recovering", "reconfiguring":
		return true
	}
	switch s.SignalState {
	case "connecting", "joining", "reconnecting":
		return true
	}
	return false
}

func connectionColor(s core.Snapshot, dark bool) ui.Color {
	if s.EngineState == "error" || s.SignalState == "error" {
		return ui.Hex("#B46E58")
	}
	if connectionPending(s) {
		return palette(dark, "#A17324", "#E8BE68")
	}
	if s.RunRequested && (s.SignalState == "joined" || s.SignalState == "delegated") {
		return stateColor("joined")
	}
	return stateColor(s.EngineState)
}

func statusIndicator(c *ui.Context, color ui.Color, animate, reduced bool) {
	ui.Box(c).Size(14, 14).Draw(func(p *ui.Painter, r ui.Rect) {
		center := ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
		if !animate || reduced {
			p.Fill(ui.Rect{X: center.X - 3, Y: center.Y - 3, W: 6, H: 6}, color, 3)
			return
		}
		period := int64(1400 * time.Millisecond)
		phase := float32(float64(p.Now().UnixNano()%period) / float64(period))
		for _, offset := range []float32{0, .5} {
			progress := phase + offset
			if progress >= 1 {
				progress--
			}
			var ring ui.Path
			ring.Circle(center.X, center.Y, 2.2+progress*4.6)
			p.StrokePath(&ring, 1, color.Alpha((1-progress)*.48))
		}
		p.Fill(ui.Rect{X: center.X - 3, Y: center.Y - 3, W: 6, H: 6}, color, 3)
		p.AnimationFrameRate(30)
	})
}

func (a *desktopApp) view(c *ui.Context) {
	c.SetTheme(theme(a.dark))
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if a.serviceOpen {
			a.serviceOpen = false
			return
		}
		a.page, a.boardFocus = pageHome, ""
	})
	ui.Column(c).Fill().Background(paper(a.dark)).Children(func() {
		a.topbar(c)
		content := ui.Box(c).Grow(1).FillWidth().Clip()
		content.Children(func() {
			motion := a.motion()
			page := ui.Column(c.Key(fmt.Sprintf("page-%d", a.page))).Fill().Gap(0)
			page.Transition(ui.ElementTransition{Animation: &motion, Enter: &ui.Motion{Y: 12}, Exit: &ui.Motion{Y: -8}, ExitDuration: 130 * time.Millisecond})
			page.Children(func() {
				switch a.page {
				case pageHome:
					a.home(c)
				case pageServices:
					a.services(c)
				case pageDevices:
					a.detailPage(c, "devices")
				case pageDiagnostics:
					a.detailPage(c, "diagnostics")
				case pageVoice:
					a.detailPage(c, "voice")
				case pagePunch:
					a.punchPage(c)
				case pageLogs:
					a.logs(c)
				case pageSettings:
					a.settings(c)
				}
			})
			if a.toast != "" {
				ui.Row(c.Key("toast")).Absolute().Bottom(18).Left(24).Padding(12, 18).Gap(12).Radius(10).
					Background(ink(a.dark)).Transition(ui.ElementTransition{Animation: &motion, Enter: &ui.Motion{Y: 12}, Exit: &ui.Motion{Y: 8}}).
					Children(func() {
						ui.Text(c, a.toast).FontSize(13).TextColor(paper(a.dark))
						iconButton(c, iconClose, "关闭消息", !a.dark, func() { a.toast = "" })
					})
			}
		})
	})
}

func (a *desktopApp) topbar(c *ui.Context) {
	bar := c.TitleBar()
	ui.Row(c).FillWidth().Height(64).Padding(0, bar.Right+22, 0, bar.Left+20).Gap(18).AlignItems(ui.Center).DragWindow().Children(func() {
		ui.Row(c).Padding(3).Gap(2).Radius(12).Background(sheet(a.dark)).Children(func() {
			for _, tab := range []struct {
				name string
				page int
			}{{"连接", pageHome}, {"日志", pageLogs}, {"服务", pageServices}} {
				tab := tab
				on := a.page == tab.page || tab.page == pageHome && a.page != pageServices && a.page != pageLogs && a.page != pageSettings
				b := ui.ButtonBase(c.Key(tab.page)).Padding(7, 22).Radius(9).OnClick(func() { a.page, a.boardFocus = tab.page, "" })
				bg, fg := ui.Transparent, muted(a.dark)
				if on {
					bg, fg = accent(a.dark), palette(a.dark, "#FFFFFF", "#24221F")
				}
				if b.Hovered() && !on {
					bg = hair(a.dark)
					fg = ink(a.dark)
				}
				b.Background(b.AnimateColor("tab", bg, a.motion())).Children(func() { ui.Text(c, tab.name).FontSize(14).FontWeight(650).TextColor(fg).NoWrap() })
			}
		})
		ui.Spacer(c)
		if a.preview {
			label(c, "界面预览 · 示例数据", 11, muted(a.dark))
		}
		ui.Row(c).Gap(7).Padding(6, 13).Radius(30).Background(sheet(a.dark)).AlignItems(ui.Center).Children(func() {
			statusIndicator(c, connectionColor(a.snapshot, a.dark), connectionPending(a.snapshot), a.reduceMotion)
			ui.Text(c, statusLabel(a.snapshot)).FontSize(12).FontWeight(600).TextColor(ink(a.dark)).NoWrap()
		})
		title := "开始连接"
		if a.snapshot.RunRequested {
			title = "断开连接"
		}
		actionButton(c.Key("connection-control"), iconPower, title, true, a.dark, func() { text := a.configText; go a.toggleConnection(text) }).Label("连接启停")
		actionButton(c, iconSettings, "设置", false, a.dark, func() { a.page = pageSettings })
	})
}

func label(c *ui.Context, s string, size float32, color ui.Color) {
	ui.Text(c, s).FontSize(size).TextColor(color)
}
func kicker(c *ui.Context, s string, dark bool) {
	ui.Text(c, s).FontSize(11).FontWeight(600).LetterSpacing(1.2).TextColor(muted(dark)).NoWrap()
}
func dot(c *ui.Context, col ui.Color) { ui.Box(c).Size(7, 7).Radius(4).Background(col) }
func actionButton(c *ui.Context, icon *ui.SVG, title string, primary, dark bool, fn func()) ui.Element {
	b := ui.ButtonBase(c).Padding(9, 15).Radius(30).OnClick(fn)
	bg, fg := sheet(dark), ink(dark)
	if primary {
		bg, fg = accent(dark), palette(dark, "#FFFFFF", "#24221F")
	}
	if b.Hovered() {
		bg = bg.Mix(ink(dark), .075)
	}
	b.Background(b.AnimateColor("hover", bg, ui.Animation{Duration: 170 * time.Millisecond}))
	return b.Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).Size(16, 16).TextColor(fg)
			}
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(fg).NoWrap()
		})
	})
}
func iconButton(c *ui.Context, icon *ui.SVG, title string, dark bool, fn func()) ui.Element {
	b := ui.ButtonBase(c).Size(30, 30).Radius(7).Center().Label(title).OnClick(fn)
	if b.Hovered() {
		b.Background(sheet(dark))
	}
	return b.Children(func() { ui.Icon(c, icon).Size(17, 17).TextColor(muted(dark)) })
}
func separator(c *ui.Context, dark bool) { ui.Box(c).FillWidth().Height(1).Background(hair(dark)) }
func infoLine(c *ui.Context, key, value string, dark bool) {
	ui.Row(c).FillWidth().Gap(14).Padding(7, 0).AlignItems(ui.Center).Children(func() {
		label(c, key, 12, muted(dark))
		ui.Spacer(c)
		ui.Text(c, valueOr(value, "—")).MaxWidthPercent(70).FontSize(12).TextColor(ink(dark)).SingleLine()
	})
}
func pageHead(c *ui.Context, title, count, subtitle string, dark bool, actions func()) {
	ui.Row(c).FillWidth().Padding(18, 26, 20, 26).Gap(14).AlignItems(ui.End).Children(func() {
		ui.Column(c).Grow(1).Gap(6).Children(func() {
			kicker(c, title, dark)
			ui.Row(c).Gap(12).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, count).FontSize(34).FontWeight(700).LetterSpacing(-.8).TextColor(ink(dark))
				label(c, subtitle, 12, muted(dark))
			})
		})
		if actions != nil {
			actions()
		}
	})
}
