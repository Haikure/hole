package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

func TestPunchActivityIgnoresPreviousAttemptAndRound(t *testing.T) {
	process := previewPunchProcess(3 * time.Second)
	process.Attempts = append(process.Attempts, core.NATPunchProcessRun{Generation: 2, State: "running"})
	if e := latestPunchActivity(process).event; e.Sequence != 0 {
		t.Fatal("new attempt reused an older packet", e)
	}
	process.Events = append(process.Events, core.NATPunchProcessEvent{Generation: 2, Sequence: 100, Round: 1, Kind: "probe_sent"})
	process.Attempts[1].Rounds = []core.NATPunchProcessRound{{Round: 2}}
	if e := latestPunchActivity(process).event; e.Sequence != 0 {
		t.Fatal("new round reused an older packet", e)
	}
	process.Events = append(process.Events, core.NATPunchProcessEvent{Generation: 2, Sequence: 101, Round: 2, Kind: "ice_selected"})
	if e := latestPunchActivity(process).event; e.Sequence != 101 {
		t.Fatal("current round did not show its selected route", e)
	}
}

func TestPunchMotionStopsAndDoesNotLoop(t *testing.T) {
	activity := latestPunchActivity(previewPunchProcess(3 * time.Second))
	now := time.Unix(100, 0)
	var motion punchMotion
	motion.observe("peer", activity, now, false)
	if fraction, moving := motion.progress(now.Add(275 * time.Millisecond)); !moving || fraction != .5 {
		t.Fatalf("packet did not reach midpoint: %v %v", fraction, moving)
	}
	motion.observe("peer", activity, now.Add(time.Second), false)
	if _, moving := motion.progress(now.Add(time.Second)); moving {
		t.Fatal("unchanged record replayed the packet")
	}
	for _, state := range []string{"connected", "failed", "cancelled"} {
		activity.event.Sequence++
		activity.run.State = state
		motion.observe("peer", activity, now, false)
		if _, moving := motion.progress(now); moving {
			t.Fatal("finished attempt is still moving", state)
		}
	}
	activity.run.State = "running"
	activity.event.Sequence++
	motion.observe("peer", activity, now, true)
	if _, moving := motion.progress(now); moving {
		t.Fatal("reduced motion still animates packets")
	}
	activity.event.Sequence++
	activity.event.Kind = "ice_selected"
	motion.observe("peer", activity, now, false)
	if _, moving := motion.progress(now); moving {
		t.Fatal("selected route invented a packet")
	}
}

func TestPunchActivityFitsSmallWindow(t *testing.T) {
	app := &desktopApp{preview: true, reduceMotion: true, configText: previewConfig(), snapshot: previewSnapshot()}
	app.openPunch("preview-laptop")
	view := ui.NewTester(app.view, 900, 620)
	view.Advance(time.Second)
	for _, name := range []string{"打洞活动", "打洞报文方向", "返回设备", "连接启停"} {
		r, ok := view.Find(name)
		if !ok || r.W <= 0 || r.H <= 0 || r.X < 0 || r.Y < 0 || r.X+r.W > 900 || r.Y+r.H > 620 {
			t.Fatalf("%s is clipped: %+v", name, r)
		}
	}
	if !view.HasText("UDP 端口探测") || !view.HasText("192.168.1.12:51820") {
		t.Fatal("current phase or endpoint missing")
	}
	if err := view.Click("返回设备"); err != nil || app.page != pageHome || app.boardFocus != "devices" {
		t.Fatal("cannot return to device panel", err)
	}
	app.preview = false
	app.openPunch("another-peer")
	if len(app.punch.Events) != 0 || app.punch.PeerID != "" {
		t.Fatal("opening a different peer retained the old process")
	}
}
