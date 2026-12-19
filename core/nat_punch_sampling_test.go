package core

import (
	"context"
	"net"
	"slices"
	"testing"
	"time"

	"hole/core/natprobe"
)

func TestNATSamplingQueuedCancellationIsVisibleToRequestingAttempt(t *testing.T) {
	c, p := lifecycleCoordinator(t)
	c.desired.Config.ICE.NATSTUNURLs = []string{"stun:192.0.2.1:3478"}
	c.natDeferProbe = true
	platform := natBudgetPlatform{remaining: make(chan time.Duration, 6)}
	c.platform = platform
	releaseGate, err := c.natAllocation.acquire(c.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseGate()
	process := &natProcessRecorder{}
	run := process.begin(p.ready)
	c.requestNATProbeForConnection(run)
	discovery := c.localNATProcess()
	if discovery == nil || process.snapshot(0).Attempts[0].Discovery == nil {
		t.Fatal("requesting attempt did not attach the pending discovery")
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.ctx = ctx
	done := make(chan struct{})
	go func() { defer close(done); c.monitorNAT() }()
	defer func() { cancel(); <-done }()
	waitState := func(state string) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			value := process.snapshot(0).Attempts[0].Discovery
			if value != nil && len(value.Attempts) == 1 && value.Attempts[0].State == state {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("discovery did not reach", state)
	}
	waitState("running")
	if c.localNATProcess() != discovery || discovery.snapshot(0).Attempts[0].Stage != "reservation" {
		t.Fatal("monitor replaced the requesting attempt's queued discovery")
	}
	releasePunch := c.prioritizeNATPunch()
	defer releasePunch()
	waitState("cancelled")
	select {
	case <-platform.remaining:
		t.Fatal("queued discovery opened a socket during foreground prediction")
	default:
	}
}

func TestPunchCalibrationRecordsUpdatedPoolModel(t *testing.T) {
	n, _, _ := simulatedNATs([2]int{1, 1}, [2]int{}, 0)
	n.sides[0].pool = true
	_, p := lifecycleCoordinator(t)
	ctx, cancel := context.WithTimeout(p.ctx, time.Second)
	defer cancel()
	a := &iceAttempt{ctx: ctx, ready: p.ready, cache: &punchCache{}, events: make(chan iceSignalMessage, 2), failed: make(chan error, 1)}
	a.ready.PunchCalibration = natPunchCalibration
	process := &natProcessRecorder{}
	a.process = process.begin(a.ready)
	s := &natPunchSession{local: poolTestSnapshot(), remote: poolTestSnapshot(), mode: "pool", config: NATPunchConfig{ScanWidth: 20}}
	a.process.models(1, s.mode, s.local, s.remote)
	a.events <- iceSignalMessage{Punch: &natPunchSignal{Kind: "calibrate", Round: 1, Trial: 1}}
	a.events <- iceSignalMessage{Punch: &natPunchSignal{Kind: "calibrated", Round: 1, Trial: 1, Mode: "pool", Result: "ok",
		Plan: &natPunchPlan{IP: "203.0.113.2", Port: 50001, Target: 50002, Width: 20, Sockets: 10}}}
	platform := &punchSimPlatform{nat: n.sides[0]}
	open := func() (net.PacketConn, error) {
		pc, err := platform.ListenPacket(ctx, "udp4", "0.0.0.0:0")
		if err == nil {
			t.Cleanup(func() { _ = pc.Close() })
		}
		return pc, err
	}
	pc, err := open()
	if err != nil {
		t.Fatal(err)
	}
	previous := ""
	plans, err := p.calibrateNATPunch(ctx, a, s, 1, []*net.UDPAddr{{IP: net.IPv4(192, 0, 2, 4), Port: 3478}}, []net.PacketConn{pc}, open, &previous, &NATPunchDiagnostic{})
	if err != nil {
		t.Fatal(err)
	}
	a.process.plans(1, 1, plans.local, plans.remote)
	value := process.snapshot(0)
	round := value.Attempts[0].Rounds[0]
	if !slices.ContainsFunc(round.LocalModel.IPEvidence, func(e natprobe.IPEvidence) bool { return e.IP == plans.local.IP }) ||
		!slices.ContainsFunc(round.PeerModel.IPEvidence, func(e natprobe.IPEvidence) bool { return e.IP == plans.remote.IP }) {
		t.Fatal("round model did not include the calibrated address pool", round)
	}
	var first, last *NATPunchProcessRound
	for _, event := range value.Events {
		if event.RoundSnapshot != nil {
			if first == nil {
				first = event.RoundSnapshot
			}
			last = event.RoundSnapshot
		}
	}
	if first == nil || last == nil || slices.ContainsFunc(first.LocalModel.IPEvidence, func(e natprobe.IPEvidence) bool { return e.IP == plans.local.IP }) ||
		!slices.ContainsFunc(last.LocalModel.IPEvidence, func(e natprobe.IPEvidence) bool { return e.IP == plans.local.IP }) {
		t.Fatal("calibration changed earlier replay history or omitted the new model")
	}
}
