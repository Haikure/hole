package main

import (
	"fmt"
	"hash/fnv"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

func latencyColor(rtt int64, look appearance) ui.Color {
	switch latencyBandFor(rtt) {
	case latencyLow:
		return successColor(look)
	case latencyMedium:
		return warningColor(look)
	case latencyHigh:
		return dangerColor(look)
	default:
		return muted(look)
	}
}

func paper(look appearance) ui.Color { return look.colors().Paper }
func sheet(look appearance) ui.Color { return look.colors().Surface }
func contentSurface(look appearance) ui.Color {
	if look.dark {
		return paper(look).Mix(ui.Hex("#000000"), .14)
	}
	return sheet(look)
}
func hair(look appearance) ui.Color         { return look.colors().Divider }
func ink(look appearance) ui.Color          { return look.colors().Text }
func muted(look appearance) ui.Color        { return look.colors().Muted }
func accent(look appearance) ui.Color       { return look.colors().Accent }
func accentText(look appearance) ui.Color   { return look.colors().AccentText }
func successColor(look appearance) ui.Color { return look.colors().Success }
func warningColor(look appearance) ui.Color { return look.colors().Warning }
func dangerColor(look appearance) ui.Color  { return look.colors().Danger }
func noticeColor(kind string, look appearance) ui.Color {
	switch kind {
	case "success":
		return successColor(look)
	case "error":
		return dangerColor(look)
	case "warning":
		return warningColor(look)
	default:
		return muted(look)
	}
}
func identityColor(id string, look appearance) ui.Color {
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	return pathColor(int(h.Sum32()%4), look)
}
func pathColor(i int, look appearance) ui.Color {
	return look.colors().Routes[i%4]
}

func theme(look appearance) *ui.Theme {
	t := ui.LightTheme()
	if look.dark {
		t = ui.DarkTheme()
	}
	t.Background, t.Surface = paper(look), sheet(look)
	t.SurfaceHover = sheet(look).Mix(ink(look), .06)
	t.SurfacePressed = sheet(look).Mix(ink(look), .12)
	t.Border, t.Text, t.TextMuted = ui.Transparent, ink(look), muted(look)
	t.Accent, t.AccentHover, t.AccentPressed = accent(look), accent(look).Mix(ink(look), .08), accent(look).Mix(ink(look), .15)
	t.AccentText = accentText(look)
	t.Success, t.Warning, t.Danger = successColor(look), warningColor(look), dangerColor(look)
	t.Radius = 8
	return t
}

func (a *desktopApp) motion() ui.Animation {
	duration := 520 * time.Millisecond
	if a.reduceMotion {
		duration = time.Nanosecond
	}
	return ui.Animation{Duration: duration, Ease: ui.CubicBezier(.32, .86, .22, 1)}
}

// Keep the previous view until its exit finishes. Separate identities are
// essential: reusing a content node replaces its children before it can move.
func (a *desktopApp) slide() ui.ElementTransition {
	if a.reduceMotion {
		return ui.ElementTransition{Duration: -1}
	}
	motion := a.motion()
	return ui.ElementTransition{Animation: &motion, Colors: true,
		Enter: &ui.Motion{X: 36}, Exit: &ui.Motion{X: -24}, ExitDuration: 180 * time.Millisecond}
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

func connectionColor(s core.Snapshot, look appearance) ui.Color {
	if s.EngineState == "error" || s.SignalState == "error" {
		return dangerColor(look)
	}
	if connectionPending(s) {
		return warningColor(look)
	}
	if s.RunRequested && (s.SignalState == "joined" || s.SignalState == "delegated") {
		return successColor(look)
	}
	return stateColor(s.EngineState, look)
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
	c.SetTheme(theme(a.appearance()))
	c.OnWindowShortcut(ui.Cmd, ui.KeyQ, a.requestQuit)
	c.OnWindowShortcut(0, ui.KeyEscape, func() {
		if a.confirmAction != nil {
			a.confirmAction, a.confirmOpen = nil, false
			return
		}
		if a.serviceOpen {
			a.serviceOpen = false
			return
		}
		a.page, a.boardFocus = pageHome, ""
	})
	ui.Column(c).Fill().Background(paper(a.appearance())).Children(func() {
		a.topbar(c)
		content := ui.Box(c).Grow(1).FillWidth().Clip()
		content.Children(func() {
			motion := a.motion()
			page := ui.Column(c.Key(fmt.Sprintf("page-%d", a.page))).Absolute().Fill().Gap(0)
			page.Transition(a.slide())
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
				ui.Row(c.Key("toast")).Absolute().Bottom(18).Left(24).Right(24).Padding(12, 18).Gap(12).Radius(10).
					Background(ink(a.appearance())).Transition(ui.ElementTransition{Animation: &motion, Enter: &ui.Motion{Y: 12}, Exit: &ui.Motion{Y: 8}}).
					Children(func() {
						ui.Text(c, a.toast).Grow(1).FontSize(13).TextColor(paper(a.appearance()))
						iconButton(c, iconClose, "关闭消息", a.appearance().withDark(!a.dark), func() { a.toast = "" })
					})
			}
		})
		if a.confirmOpen {
			a.confirmation(c)
		}
	})
}

func (a *desktopApp) topbar(c *ui.Context) {
	bar := c.TitleBar()
	ui.Row(c).FillWidth().Height(64).Padding(0, bar.Right+22, 0, bar.Left+20).Gap(18).AlignItems(ui.Center).DragWindow().Children(func() {
		ui.Row(c).Padding(3).Gap(2).Radius(12).Background(sheet(a.appearance())).Children(func() {
			for _, tab := range []struct {
				name string
				page int
			}{{"连接", pageHome}, {"日志", pageLogs}, {"服务", pageServices}} {
				tab := tab
				on := a.page == tab.page || tab.page == pageHome && a.page != pageServices && a.page != pageLogs && a.page != pageSettings
				b := ui.ButtonBase(c.Key(tab.page)).Padding(7, 22).Radius(9).OnClick(func() { a.page, a.boardFocus = tab.page, "" })
				bg, fg := ui.Transparent, muted(a.appearance())
				if on {
					bg, fg = accent(a.appearance()), accentText(a.appearance())
				}
				if b.Hovered() && !on {
					bg = hair(a.appearance())
					fg = ink(a.appearance())
				}
				b.Background(b.AnimateColor("tab", bg, a.motion())).Children(func() { ui.Text(c, tab.name).FontSize(14).FontWeight(650).TextColor(fg).NoWrap() })
			}
		})
		ui.Spacer(c)
		if a.preview {
			label(c, "界面预览 · 示例数据", 11, muted(a.appearance()))
		}
		ui.Row(c).Gap(7).Padding(6, 13).Radius(30).Background(sheet(a.appearance())).AlignItems(ui.Center).Children(func() {
			statusIndicator(c, connectionColor(a.snapshot, a.appearance()), connectionPending(a.snapshot), a.reduceMotion)
			ui.Text(c, statusLabel(a.snapshot)).FontSize(12).FontWeight(600).TextColor(ink(a.appearance())).NoWrap()
		})
		title := "开始连接"
		if a.snapshot.RunRequested {
			title = "断开连接"
		}
		actionButton(c.Key("connection-control"), iconPower, title, true, a.appearance(), func() { text := a.configText; go a.toggleConnection(text) }).Label("连接启停").Disabled(a.configSaving)
		actionButton(c, iconSettings, "设置", false, a.appearance(), func() { a.page = pageSettings })
	})
}

func label(c *ui.Context, s string, size float32, color ui.Color) {
	ui.Text(c, s).FontSize(max(12, size)).TextColor(color)
}
func kicker(c *ui.Context, s string, look appearance) {
	ui.Text(c, s).FontSize(12).FontWeight(600).LetterSpacing(.6).TextColor(muted(look)).NoWrap()
}
func dot(c *ui.Context, col ui.Color) { ui.Box(c).Size(7, 7).Radius(4).Background(col) }
func actionButton(c *ui.Context, icon *ui.SVG, title string, primary bool, look appearance, fn func()) ui.Element {
	b := ui.ButtonBase(c).Padding(9, 15).Radius(30).OnClick(fn)
	bg, fg := sheet(look), ink(look)
	if primary {
		bg, fg = accent(look), accentText(look)
	}
	if b.Hovered() {
		bg = bg.Mix(ink(look), .075)
	}
	b.Background(b.AnimateColor("hover", bg, ui.Animation{Duration: 170 * time.Millisecond}))
	return b.Children(func() {
		ui.Row(c).Gap(7).AlignItems(ui.Center).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).Size(16, 16).TextColor(fg)
			}
			ui.Text(c, title).FontSize(13).FontWeight(600).TextColor(fg).NoWrap()
		})
	})
}
func iconButton(c *ui.Context, icon *ui.SVG, title string, look appearance, fn func()) ui.Element {
	b := ui.ButtonBase(c).Size(30, 30).Radius(7).Center().Label(title).OnClick(fn)
	if b.Hovered() {
		b.Background(sheet(look))
	}
	return b.Children(func() { ui.Icon(c, icon).Size(17, 17).TextColor(muted(look)) })
}
func separator(c *ui.Context, look appearance) {
	ui.Box(c).FillWidth().Height(1).Background(hair(look))
}
func infoLine(c *ui.Context, key, value string, look appearance) {
	ui.Row(c).FillWidth().Gap(14).Padding(7, 0).AlignItems(ui.Center).Children(func() {
		label(c, key, 12, muted(look))
		ui.Spacer(c)
		ui.Text(c, valueOr(value, "—")).MaxWidthPercent(70).FontSize(12).TextColor(ink(look)).SingleLine()
	})
}
func pageHead(c *ui.Context, title, count, subtitle string, look appearance, actions func()) {
	ui.Row(c).FillWidth().Padding(18, 26, 20, 26).Gap(14).AlignItems(ui.End).Children(func() {
		ui.Column(c).Grow(1).Gap(6).Children(func() {
			kicker(c, title, look)
			ui.Row(c).Gap(12).AlignItems(ui.Baseline).Children(func() {
				ui.Text(c, count).FontSize(34).FontWeight(700).LetterSpacing(-.8).TextColor(ink(look))
				label(c, subtitle, 12, muted(look))
			})
		})
		if actions != nil {
			actions()
		}
	})
}
