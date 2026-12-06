package main

import (
	"bytes"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"hole/core"
)

func TestDeviceOverviewAndConnectionButton(t *testing.T) {
	for _, size := range [][2]int{{900, 620}, {1260, 850}} {
		a := &desktopApp{preview: true, reduceMotion: true, configText: previewConfig(), snapshot: previewSnapshot()}
		a.seedPreview()
		view := ui.NewTester(a.view, size[0], size[1])
		if err := view.Click("当前设备"); err != nil {
			t.Fatal(err)
		}
		view.Advance(600 * time.Millisecond)
		if a.page != pageHome || a.boardFocus != "hero" || !view.HasText("连接与网络") || !view.HasText("studio-desktop") || !view.HasText("房间 · studio") {
			t.Fatal("the device card must expand its live identity and network details")
		}
		if err := view.Click("收起面板"); err != nil {
			t.Fatalf("%dx%d: %v", size[0], size[1], err)
		}
		view.Advance(600 * time.Millisecond)
		a.settingsTab = 2
		if err := view.Click("连接配置"); err != nil {
			t.Fatal(err)
		}
		view.Advance(600 * time.Millisecond)
		if a.page != pageSettings || a.settingsTab != 0 {
			t.Fatal("the explicit connection button must open connection settings")
		}
	}
	a := &desktopApp{preview: true, reduceMotion: true, configText: previewConfig(), snapshot: previewSnapshot(), boardFocus: "traffic"}
	view := ui.NewTester(a.view, 1260, 850)
	if !view.HasText("studio-desktop") || !view.HasText("房间 · studio") {
		t.Fatal("the shortest compact device card lost its room or device name")
	}
}

func TestTrafficHistoryStableBucketsAndPeerStatistics(t *testing.T) {
	end := time.Unix(1_800_000_000, 0)
	history := []trafficFrame{}
	for i := 0; i < 95; i++ {
		at := end.Add(time.Duration(i-94) * time.Second)
		history = append(history, trafficFrame{Start: at.Add(-time.Second), End: at, Total: trafficSample{Sent: float64(i), Received: float64(i * 2)}, Peers: map[string]trafficSample{"peer": {Sent: 10, Received: 20}}})
	}
	before := trafficBuckets(history, 30, "")
	for i := 1; i <= 3; i++ {
		history = append(history, trafficFrame{Start: end.Add(time.Duration(i-1) * time.Second), End: end.Add(time.Duration(i) * time.Second), Total: trafficSample{Sent: 500}})
	}
	after := trafficBuckets(history, 30, "")
	for i := 1; i < len(before); i++ {
		if before[i] != after[i-1] {
			t.Fatalf("completed column changed while scrolling: before=%+v after=%+v", before[i], after[i-1])
		}
	}
	stats := historyStats(history, "peer")
	if stats.Seconds != 87 || stats.Average.Sent != 10 || stats.Bytes.Received != 1740 || stats.Peak.Received != 20 {
		t.Fatalf("peer statistics included unobserved time or other devices: %+v", stats)
	}
	if last := trafficBuckets(history, 30, "peer")[29]; last.Seconds != 0 {
		t.Fatalf("a disconnected peer's missing interval became zero traffic: %+v", last)
	}
	a := &desktopApp{}
	large := a.trafficScale("all", 900_000)
	if small := a.trafficScale("all", 10); small != large {
		t.Fatal("expiry of a peak rescaled the remaining history")
	}
	// Sampling intervals need not land exactly on a bucket boundary.
	irregular := []trafficFrame{{Start: end.Add(-2500 * time.Millisecond), End: end, Total: trafficSample{Sent: 100, Received: 200}}}
	irregularStats := historyStats(irregular, "")
	if irregularStats.Bytes.Sent != 250 || irregularStats.Average.Received != 200 {
		t.Fatalf("rates were not weighted by their actual sampling duration: %+v", irregularStats)
	}
}

func TestTrafficDetailSelectionAndHover(t *testing.T) {
	a := &desktopApp{preview: true, reduceMotion: true, configText: previewConfig(), snapshot: previewSnapshot(), boardFocus: "traffic"}
	a.seedPreview()
	view := ui.NewTester(a.view, 900, 1000)
	if !view.HasText("窗口传输量") || !view.HasText("采样峰值") || !view.HasText("设备流量") {
		t.Fatal("expanded traffic view is missing statistics or device detail")
	}
	chart, ok := view.Find("流量历史图")
	if !ok {
		t.Fatal("expanded traffic chart is missing")
	}
	before := append([]byte(nil), view.Image().Pix...)
	view.Move(chart.X+chart.W*.6, chart.Y+chart.H*.6)
	if bytes.Equal(before, view.Image().Pix) {
		t.Fatal("hovering the chart did not reveal the timestamp and directional rates")
	}
	if err := view.Click("流量设备 home-nas"); err != nil {
		t.Fatal(err)
	}
	if a.trafficPeer != "home-nas" {
		t.Fatal("clicking a device did not select its recorded history")
	}
	if err := view.Click("流量设备筛选"); err != nil {
		t.Fatal(err)
	}
	if err := view.Click("全部设备"); err != nil {
		t.Fatal(err)
	}
	if a.trafficPeer != "" {
		t.Fatal("the all-device option did not restore aggregate history")
	}
}

func TestRoutePacketsFinishAfterTrafficStops(t *testing.T) {
	stream := packetStream{}
	stream.advance(0, 250_000, 500, true)
	if len(stream.packets) != 1 || stream.packets[0].progress != 0 {
		t.Fatal("a new packet must start at the route origin")
	}
	last := float64(0)
	arrived := false
	for i := 0; i < 200 && len(stream.packets) > 0; i++ {
		stream.advance(.05, 0, 500, false)
		if len(stream.packets) > 0 {
			p := stream.packets[0]
			if p.progress <= last || math.IsNaN(p.progress) {
				t.Fatal("a packet jumped or stopped when the reported rate fell to zero")
			}
			last = p.progress
			arrived = p.progress == 1
		}
	}
	if !arrived || len(stream.packets) != 0 {
		t.Fatal("an emitted packet disappeared before reaching the destination")
	}
}

func TestQuitAllowsWindowToClose(t *testing.T) {
	a := &desktopApp{}
	e := &mygo.CloseEvent{}
	a.windowClosing(e)
	if !e.DefaultPrevented() {
		t.Fatal("ordinary window close must preserve the tray workflow")
	}
	a.quitting.Store(true)
	e = &mygo.CloseEvent{}
	a.windowClosing(e)
	if e.DefaultPrevented() {
		t.Fatal("explicit app quit was intercepted by the close-to-tray handler")
	}
}

func TestNATOverviewUsesSharedPresentationAndProgress(t *testing.T) {
	a := &desktopApp{preview: true, reduceMotion: true, configText: previewConfig(), snapshot: previewSnapshot(), page: pageDiagnostics}
	a.snapshot.NATDiagnostic = core.NATDiagnostic{State: "complete", Title: "地址受限锥型", Badge: "入站受限", Tone: "blue", Highlights: []core.DiagnosticTile{{Icon: "mapping", Label: "映射行为", Value: "核心给出的映射结论"}}}
	view := ui.NewTester(a.view, 900, 620)
	if !view.HasText("核心给出的映射结论") {
		t.Fatal("desktop must display the core's diagnostic tiles")
	}
	a.snapshot.NATDiagnostic = core.NATDiagnostic{State: "probing", Title: "正在检测网络", Badge: "检测中"}
	view.Frame()
	if _, ok := view.Find("NAT 检测进度"); !ok {
		t.Fatal("a running probe has no visible progress indicator")
	}
	if !view.HasText("取消检测") {
		t.Fatal("a running probe cannot be cancelled")
	}
	a.reduceMotion = false
	view.Frame()
	before := append([]byte(nil), view.Image().Pix...)
	view.Advance(200 * time.Millisecond)
	if bytes.Equal(before, view.Image().Pix) {
		t.Fatal("the running probe does not animate")
	}
	a.snapshot.NATDiagnostic.State = "complete"
	view.Frame()
	if _, ok := view.Find("NAT 检测进度"); ok {
		t.Fatal("probe progress stayed visible after completion")
	}
}
