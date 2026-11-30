package main

// #include <stdlib.h>
import "C"

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gen2brain/malgo"
	"hole/mobile"
)

type voiceAudioDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func listVoiceAudioDevices() (inputs, outputs []voiceAudioDevice, err error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("无法读取音频设备：%w", err)
	}
	defer ctx.Free()
	defer ctx.Uninit()
	list := func(kind malgo.DeviceType) ([]voiceAudioDevice, error) {
		devices, err := ctx.Devices(kind)
		if err != nil {
			return nil, err
		}
		choices := make([]voiceAudioDevice, 0, len(devices))
		for _, device := range devices {
			choices = append(choices, voiceAudioDevice{ID: device.ID.String(), Name: device.Name()})
		}
		return choices, nil
	}
	inputs, err = list(malgo.Capture)
	if err != nil {
		return nil, nil, fmt.Errorf("无法读取麦克风列表：%w", err)
	}
	outputs, err = list(malgo.Playback)
	if err != nil {
		return nil, nil, fmt.Errorf("无法读取扬声器列表：%w", err)
	}
	return inputs, outputs, nil
}

func resolveVoiceAudioDevice(ctx malgo.Context, kind malgo.DeviceType, choice voiceAudioDevice) (*malgo.DeviceID, error) {
	if choice.ID == "" {
		return nil, nil
	}
	devices, err := ctx.Devices(kind)
	if err != nil {
		return nil, err
	}
	for _, device := range devices {
		if device.ID.String() == choice.ID {
			return &device.ID, nil
		}
	}
	return nil, fmt.Errorf("设备“%s”未连接，请刷新设备列表或选择系统默认", valueOr(choice.Name, "已选择的设备"))
}

type voiceAudio struct {
	engine      *mobile.Engine
	context     *malgo.AllocatedContext
	device      *malgo.Device
	sequence    atomic.Int64
	muted       atomic.Bool
	muteApplied atomic.Bool
	active      atomic.Bool
	frames      atomic.Uint64
	mu          sync.Mutex
	capture     []byte
	playback    []byte
	failure     string
}

func openVoiceAudio(engine *mobile.Engine, muted bool, input, output voiceAudioDevice) (*voiceAudio, error) {
	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return nil, fmt.Errorf("无法初始化桌面音频：%w", err)
	}
	a := &voiceAudio{engine: engine, context: ctx}
	a.muted.Store(muted)
	config := malgo.DefaultDeviceConfig(malgo.Duplex)
	config.SampleRate = 48000
	config.PeriodSizeInMilliseconds = 20
	config.Capture.Format = malgo.FormatS16
	config.Capture.Channels = 1
	config.Playback.Format = malgo.FormatS16
	config.Playback.Channels = 1
	inputID, err := resolveVoiceAudioDevice(ctx.Context, malgo.Capture, input)
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("无法选择麦克风：%w", err)
	}
	outputID, err := resolveVoiceAudioDevice(ctx.Context, malgo.Playback, output)
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("无法选择扬声器：%w", err)
	}
	// Pointer allocates C memory; InitDevice copies the IDs into the device.
	if inputID != nil {
		config.Capture.DeviceID = inputID.Pointer()
		defer C.free(config.Capture.DeviceID)
	}
	if outputID != nil {
		config.Playback.DeviceID = outputID.Pointer()
		defer C.free(config.Playback.DeviceID)
	}
	device, err := malgo.InitDevice(ctx.Context, config, malgo.DeviceCallbacks{Data: a.onFrames})
	if err != nil {
		a.Close()
		return nil, fmt.Errorf("无法打开麦克风和扬声器：%w", err)
	}
	a.device = device
	if err := device.Start(); err != nil {
		a.Close()
		return nil, fmt.Errorf("无法启动桌面音频：%w", err)
	}
	a.active.Store(true)
	return a, nil
}

func (a *voiceAudio) onFrames(output, input []byte, _ uint32) {
	if !a.muteApplied.Load() {
		if err := a.engine.SetVoiceMuted(a.muted.Load()); err == nil {
			a.muteApplied.Store(true)
		} else if !voicePending(err) {
			a.setFailure(err.Error())
		}
	}
	if !a.muted.Load() && len(input) != 0 {
		a.capture = append(a.capture, input...)
		frameBytes := mobile.VoicePCMFrameBytes()
		for len(a.capture) >= frameBytes {
			sequence := a.sequence.Add(1) - 1
			err := a.engine.PushVoicePCM(sequence, sequence*int64(mobile.VoicePCMFrameSamples()), a.capture[:frameBytes])
			if err != nil && !voicePending(err) {
				a.setFailure(err.Error())
			}
			copy(a.capture, a.capture[frameBytes:])
			a.capture = a.capture[:len(a.capture)-frameBytes]
		}
	}
	if len(output) == 0 {
		return
	}
	if len(a.playback) < len(output) {
		a.playback = append(a.playback, a.engine.PullVoicePCM(4)...)
	}
	read := copy(output, a.playback)
	for i := read; i < len(output); i++ {
		output[i] = 0
	}
	if read > 0 {
		copy(a.playback, a.playback[read:])
		a.playback = a.playback[:len(a.playback)-read]
		a.frames.Add(uint64(read / mobile.VoicePCMFrameBytes()))
	}
}

func (a *voiceAudio) SetMuted(muted bool) error {
	a.muted.Store(muted)
	a.muteApplied.Store(false)
	if err := a.engine.SetVoiceMuted(muted); err != nil {
		if !voicePending(err) {
			return err
		}
		return nil
	}
	a.muteApplied.Store(true)
	return nil
}

func (a *voiceAudio) Muted() bool { return a.muted.Load() }

func (a *voiceAudio) Status() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.failure != "" {
		return "异常：" + a.failure
	}
	if a.active.Load() {
		return "麦克风与扬声器已打开"
	}
	return "音频设备未启动"
}

func (a *voiceAudio) setFailure(message string) {
	a.mu.Lock()
	a.failure = message
	a.mu.Unlock()
}

func (a *voiceAudio) Close() {
	a.active.Store(false)
	if a.device != nil {
		a.device.Uninit()
		a.device = nil
	}
	if a.context != nil {
		_ = a.context.Uninit()
		a.context.Free()
		a.context = nil
	}
}

func voicePending(err error) bool {
	message := err.Error()
	return strings.Contains(message, `"voice_unavailable"`) || strings.Contains(message, `"voice_disabled"`)
}
