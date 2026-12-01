package main

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

func (a *desktopApp) refreshAudioDevices() {
	if a.preview || a.audioDevicesLoading {
		return
	}
	a.audioDevicesLoading = true
	a.audioDevicesError = ""
	go func() {
		inputs, outputs, err := listVoiceAudioDevices()
		update := func() {
			a.audioDevicesLoading = false
			if err != nil {
				a.audioDevicesError = err.Error()
				return
			}
			a.audioInputs, a.audioOutputs = inputs, outputs
			a.audioDevicesLoaded = true
		}
		if a.win != nil && !a.win.IsDestroyed() {
			a.win.Update(update)
		} else {
			update()
		}
	}()
}

func (a *desktopApp) selectAudioDevice(input bool, choice voiceAudioDevice) {
	a.mu.Lock()
	if input {
		a.audioInput = choice
	} else {
		a.audioOutput = choice
	}
	desired := a.audioDesired
	a.mu.Unlock()
	a.setVoiceError("")
	a.savePreferences()
	if desired && !a.preview {
		go a.restartAudio()
	}
}

func (a *desktopApp) voiceDeviceSelect(c *ui.Context, input bool) {
	title, control := "扬声器 / 耳机（输出）", "语音输出设备"
	devices := a.audioOutputs
	a.mu.Lock()
	choice := a.audioOutput
	if input {
		title, control = "麦克风（输入）", "语音输入设备"
		devices, choice = a.audioInputs, a.audioInput
	}
	a.mu.Unlock()
	options := []string{"跟随系统默认"}
	selected := options[0]
	if choice.ID != "" {
		selected = valueOr(choice.Name, "已选择的设备")
		if a.audioDevicesLoaded {
			selected += "（未连接）"
		}
	}
	used := map[string]bool{options[0]: true}
	for _, device := range devices {
		name := valueOr(device.Name, "未命名设备")
		option := name
		for n := 2; used[option]; n++ {
			option = fmt.Sprintf("%s（%d）", name, n)
		}
		used[option] = true
		options = append(options, option)
		if device.ID == choice.ID {
			selected = option
		}
	}
	ui.Column(c.Key(control)).Grow(1).Basis(0).MinWidth(0).Gap(6).Children(func() {
		label(c, title, 12, muted(a.appearance()))
		if ui.Select(c, &selected, options).FillWidth().MinWidth(0).Label(control).Changed() {
			next := voiceAudioDevice{}
			for i, option := range options[1:] {
				if option == selected {
					next = devices[i]
					break
				}
			}
			a.selectAudioDevice(input, next)
		}
	})
}
