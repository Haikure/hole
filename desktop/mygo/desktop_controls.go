package main

import (
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *desktopApp) confirm(title, detail string, action func()) {
	a.confirmTitle, a.confirmDetail, a.confirmAction = title, detail, action
	a.confirmOpen = true
}

func (a *desktopApp) confirmation(c *ui.Context) {
	ui.Modal(c.Key("confirmation"), &a.confirmOpen, func() {
		ui.Column(c).Width(460).Padding(26).Gap(20).Background(paper(a.appearance())).Radius(12).Children(func() {
			ui.Text(c, a.confirmTitle).FontSize(22).FontWeight(650).TextColor(ink(a.appearance()))
			ui.Text(c, a.confirmDetail).FillWidth().FontSize(14).TextColor(muted(a.appearance()))
			ui.Row(c).FillWidth().Gap(12).Children(func() {
				ui.Spacer(c)
				actionButton(c, iconClose, "取消", false, a.appearance(), func() { a.confirmAction, a.confirmOpen = nil, false })
				actionButton(c, iconCheck, "确认", true, a.appearance(), func() {
					action := a.confirmAction
					a.confirmAction, a.confirmOpen = nil, false
					if action != nil {
						action()
					}
				})
			})
		})
	})
	if !a.confirmOpen {
		a.confirmAction = nil
	}
}

func (a *desktopApp) requestOpenConfig() {
	if a.draftDirty() {
		a.confirm("载入其他配置", "载入后会替换当前未保存的草稿，正在运行的连接保持当前配置。", func() { go a.openConfig() })
		return
	}
	go a.openConfig()
}

func (a *desktopApp) requestQuit() {
	if a.quitting.Load() {
		return
	}
	if a.configSaving {
		if a.win != nil {
			a.win.Show()
		}
		a.setToast("配置正在保存，请完成后再退出")
		return
	}
	if a.draftDirty() || a.configNeedsSave {
		if a.win != nil {
			a.win.Show()
		}
		a.confirm("退出 Hole", "有尚未保存的配置。退出会丢失这些修改，并停止连接和语音。", func() { go a.quit() })
		return
	}
	go a.quit()
}

func (a *desktopApp) windowClosing(e *mygo.CloseEvent) {
	// App.Quit closes windows through this same callback. Only an ordinary
	// window-close request should be intercepted and sent to the tray.
	if a.quitting.Load() {
		return
	}
	e.PreventDefault()
	if a.win == nil {
		return
	}
	if a.tray != nil {
		a.win.Hide()
		return
	}
	a.win.Update(func() {
		if a.configSaving {
			a.setToast("配置正在保存，请完成后再退出")
			return
		}
		a.confirm("退出 Hole", "系统托盘不可用。退出将停止连接和语音，未保存的修改将丢失。", func() { go a.quit() })
	})
}

func (a *desktopApp) updateTray() {
	if a.tray == nil {
		return
	}
	room := valueOr(a.configIdentity().Room, "尚未配置房间")
	audio := a.currentAudio()
	muted := audio != nil && audio.Muted()
	status := fmt.Sprintf("%s · %s", room, statusLabel(a.snapshot))
	key := fmt.Sprintf("%s/%t/%t/%t/%t", status, a.snapshot.RunRequested, audio != nil, muted, a.configSaving)
	if a.trayStatus == key {
		return
	}
	a.trayStatus = key
	title := "开始连接"
	if a.snapshot.RunRequested {
		title = "断开连接"
	}
	muteTitle := "静音麦克风"
	if muted {
		muteTitle = "恢复麦克风"
	}
	a.tray.SetToolTip("Hole · " + status)
	a.tray.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
		{Label: status, Disabled: true},
		{Label: "打开 Hole", Click: func(*mygo.MenuItem, *mygo.Window) { a.win.Show() }},
		{Label: title, Disabled: a.configSaving, Click: func(*mygo.MenuItem, *mygo.Window) {
			if !a.configSaving {
				text := a.configText
				go a.toggleConnection(text)
			}
		}},
		{Label: muteTitle, Disabled: audio == nil, Click: func(*mygo.MenuItem, *mygo.Window) { go a.toggleMute() }},
		mygo.Separator(),
		{Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) { a.win.Update(a.requestQuit) }},
	}))
}
