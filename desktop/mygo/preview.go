package main

import (
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

func previewNATDiagnostic() core.NATDiagnostic {
	return core.NATDiagnostic{
		State: "complete", Tone: "blue", Badge: "入站受限", Title: "地址受限锥型",
		Summary: "不同目标共用映射，但只接收曾主动联系过的 IP 发来的数据。",
		Highlights: []core.DiagnosticTile{
			{Icon: "mapping", Label: "映射行为", Value: "与目标无关"},
			{Icon: "shield", Label: "过滤行为", Value: "依赖来源地址"},
			{Icon: "trend", Label: "端口规律", Value: "共用映射"},
			{Icon: "steps", Label: "端口步长", Value: "未知 / 尚未确认"},
			{Icon: "samples", Label: "有效样本", Value: "18"},
			{Icon: "network", Label: "不同公网映射", Value: "1"},
		},
		Sections: []core.DiagnosticSection{{Title: "映射与过滤", Fields: []core.DiagnosticField{
			{Label: "NAT 类型", Value: "地址受限锥型", Detail: "本页使用示例数据。实际结果由共享核心提供。"},
			{Label: "公网地址", Value: "203.0.113.20"},
			{Label: "映射行为", Value: "与目标无关"},
			{Label: "过滤行为", Value: "依赖来源地址"},
		}}},
	}
}

// Render actual UI frames, including control clicks and MyGo's transitions.
// This is the same view as the native window, with explicitly labelled sample data.
func renderAnimation(a *desktopApp, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	diagramOnly := a.boardFocus == "map"
	punchOnly := a.page == pagePunch
	if punchOnly {
		a.punch = previewPunchProcess(0)
		a.punchMotion = punchMotion{}
	}
	if !diagramOnly && !punchOnly {
		a.page, a.boardFocus = pageHome, ""
		a.metricPeerID, a.metricTransportID = "", ""
	}
	tester := ui.NewTester(a.view, 1100, 760)
	palette := previewPalette(a.appearance())
	lookup := make([]uint8, 32768)
	for i := range lookup {
		r, g, b := uint8((i>>10)&31)*8+4, uint8((i>>5)&31)*8+4, uint8(i&31)*8+4
		lookup[i] = uint8(palette.Index(color.RGBA{R: r, G: g, B: b, A: 255}))
	}
	animation := &gif.GIF{LoopCount: 0}
	actions := map[int]string{4: "设备节点 studio-laptop", 10: "本机节点", 14: "设备连接", 32: "收起面板", 40: "房间语音", 58: "收起面板", 66: "服务", 74: "添加服务"}
	frames, delay := 88, 8
	if diagramOnly {
		actions, frames, delay = nil, 140, 5
	}
	if punchOnly {
		actions, frames, delay = nil, 160, 5
	}
	for frame := 0; frame < frames; frame++ {
		if punchOnly {
			a.punch = previewPunchProcess(time.Duration(frame*delay) * 10 * time.Millisecond)
			tester.Frame()
		}
		if diagramOnly {
			node := map[int]string{32: "设备节点 studio-laptop", 72: "设备节点 home-nas"}[frame]
			if node != "" {
				if bounds, ok := tester.Find(node); ok {
					tester.Move(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
				}
			} else if frame == 112 {
				tester.Move(1080, 20)
			}
		}
		if name, ok := actions[frame]; ok {
			if err := tester.Click(name); err != nil {
				return fmt.Errorf("动效预览 %s: %w", name, err)
			}
		}
		tester.Advance(time.Duration(delay) * 10 * time.Millisecond)
		source := tester.Image()
		out := image.NewPaletted(source.Bounds(), palette)
		for y := 0; y < source.Bounds().Dy(); y++ {
			for x := 0; x < source.Bounds().Dx(); x++ {
				i := y*source.Stride + x*4
				index := int(source.Pix[i]>>3)<<10 | int(source.Pix[i+1]>>3)<<5 | int(source.Pix[i+2]>>3)
				out.Pix[y*out.Stride+x] = lookup[index]
			}
		}
		animation.Image = append(animation.Image, out)
		animation.Delay = append(animation.Delay, delay)
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return gif.EncodeAll(file, animation)
}

func previewPalette(look appearance) color.Palette {
	var palette color.Palette
	base := []ui.Color{ink(look), muted(look), sheet(look), hair(look), accent(look), pathColor(0, look), pathColor(1, look), pathColor(2, look), pathColor(3, look), ui.Hex("#82917A")}
	base = append(base, paper(look), ui.Hex("#FFFFFF"), successColor(look), warningColor(look), dangerColor(look))
	for _, c := range base {
		for _, fraction := range []float32{0, .13, .26, .39, .52, .65, .78, .89, .96} {
			mixed := c.Mix(paper(look), fraction)
			palette = append(palette, color.NRGBA{R: mixed.R, G: mixed.G, B: mixed.B, A: 255})
		}
	}
	return palette
}

// Synthetic process records for the labelled preview only. The live view uses
// NATPunchProcessJSON and never advances phases or invents packets on a timer.
func previewPunchProcess(elapsed time.Duration) core.NATPunchProcess {
	events := []core.NATPunchProcessEvent{
		{ElapsedMS: 0, Kind: "stage", Stage: "preparing", Title: "开始连接尝试"},
		{ElapsedMS: 600, Kind: "stun_packet", Stage: "calibration", Title: "发送 STUN 映射请求", Direction: "out", RemoteAddress: "192.0.2.10:3478"},
		{ElapsedMS: 1400, Kind: "stun_packet", Stage: "calibration", Title: "收到 STUN 映射响应", Direction: "in", RemoteAddress: "192.0.2.10:3478"},
		{ElapsedMS: 2200, Kind: "probe_sent", Stage: "udp", Title: "发送 UDP 探测报文", Direction: "out", PacketSequence: 1},
		{ElapsedMS: 3000, Kind: "probe_received", Stage: "udp", Title: "收到对端 UDP 探测", Direction: "in", PacketSequence: 1},
		{ElapsedMS: 3800, Kind: "ack_sent", Stage: "udp", Title: "发送探测确认 ACK", Direction: "out", PacketSequence: 2},
		{ElapsedMS: 4600, Kind: "ack_received", Stage: "udp", Title: "收到对端确认 ACK", Direction: "in", PacketSequence: 2},
		{ElapsedMS: 5400, Kind: "socket_selected", Stage: "quic", Title: "选中已验证的 UDP 线路", AddressSource: "selected_route"},
		{ElapsedMS: 5900, Kind: "stage", Stage: "mux", Title: "QUIC 握手完成，校验对端身份"},
		{ElapsedMS: 6400, Kind: "finished", Stage: "connected", Title: "业务通道就绪", Result: "connected"},
	}
	start := time.Date(2026, 1, 1, 14, 20, 10, 0, time.Local)
	run := core.NATPunchProcessRun{Generation: 1, Phase: "punch", State: "running", Stage: "preparing", StartedAt: start.Format(time.RFC3339Nano), ElapsedMS: min(elapsed.Milliseconds(), 6400)}
	process := core.NATPunchProcess{TransportID: "preview-laptop", PeerID: "studio-laptop"}
	for i, e := range events {
		if e.ElapsedMS > elapsed.Milliseconds() {
			break
		}
		e.Sequence, e.Generation, e.Round, e.Trial = uint64(i+1), 1, 1, 1
		e.Time = start.Add(time.Duration(e.ElapsedMS) * time.Millisecond).Format(time.RFC3339Nano)
		if punchDatagram(e) || e.Kind == "socket_selected" {
			e.SocketID, e.LocalAddress = "udp/1", "192.168.1.12:51820"
			e.BoundAddress, e.LocalAddressSource = "0.0.0.0:51820", "selected_network"
			e.RemoteAddress = valueOr(e.RemoteAddress, "203.0.113.24:41628")
		}
		run.Stage, process.Sequence = e.Stage, e.Sequence
		process.Events = append(process.Events, e)
		if e.Kind == "finished" {
			run.State, run.FinishedAt = e.Result, e.Time
		}
	}
	run.Rounds = []core.NATPunchProcessRound{{Round: 1, Trial: 1, Stage: run.Stage, Targets: []string{"203.0.113.24:41628"}}}
	process.Attempts = []core.NATPunchProcessRun{run}
	return process
}
