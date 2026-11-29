package core

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

// Exercise the real packet loop: signaling and compensation may take longer
// than the UDP budget, but cannot send probes early or consume that budget.
func TestPunchWorkerStartGatesPacketsAndPreservesBudget(t *testing.T) {
	c, p := lifecycleCoordinator(t)
	n, sockets, targets := simulatedNATs([2]int{1, 1}, [2]int{}, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	a := &iceAttempt{ctx: ctx, ready: p.ready, events: make(chan iceSignalMessage, 8), failed: make(chan error, 1)}
	attempt := newNATPunchAttempt(sockets[0])
	defer attempt.close()
	for _, side := range sockets {
		for _, pc := range side {
			defer pc.Close()
		}
	}
	attempt.runTimeout = 250 * time.Millisecond
	attempt.start = func(ctx context.Context) error { return p.startNATPunch(ctx, a, 1, 2) }
	done := make(chan error, 1)
	go func() {
		_, err := attempt.run(ctx, true, 1, []byte("start"), []*net.UDPAddr{targets[1]}, nil)
		done <- err
	}()
	read := func(kind string) *natPunchSignal {
		t.Helper()
		select {
		case m := <-c.sink.messages:
			if m.Punch == nil || m.Punch.Kind != kind || m.Punch.Trial != 2 {
				t.Fatalf("unexpected message: %+v", m)
			}
			return m.Punch
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return nil
		}
	}
	probe := read("start_probe")
	// Delay the Worker echo beyond the entire UDP budget.
	time.Sleep(300 * time.Millisecond)
	a.events <- iceSignalMessage{Punch: &natPunchSignal{Kind: "start_echo", Round: 1, Trial: 1, Nonce: "old"}}
	a.events <- iceSignalMessage{Punch: &natPunchSignal{Kind: "start_echo", Round: 1, Trial: 2, Nonce: probe.Nonce}}
	ready := read("start_ready")
	if ready.RTTMS < 300 || ready.Nonce != probe.Nonce {
		t.Fatalf("RTT did not cover the signaling round trip: %+v", ready)
	}
	n.mu.Lock()
	writes := n.writes
	n.mu.Unlock()
	if writes != 0 {
		t.Fatalf("sent %d packets before Worker GO", writes)
	}
	started := time.Now()
	a.events <- iceSignalMessage{Punch: &natPunchSignal{Kind: "go", Round: 1, Trial: 2, Nonce: probe.Nonce, DelayMS: 200}}
	time.Sleep(80 * time.Millisecond)
	n.mu.Lock()
	writes = n.writes
	n.mu.Unlock()
	if writes != 0 {
		t.Fatalf("sent %d packets before compensation ended", writes)
	}
	if err := <-done; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if time.Since(started) < 450*time.Millisecond || attempt.diagnostic.ProbesSent < 2 {
		t.Fatalf("start wait consumed UDP budget: elapsed=%s probes=%d", time.Since(started), attempt.diagnostic.ProbesSent)
	}
}

func TestPunchWorkerStartRejectsInvalidCommandsAndCancels(t *testing.T) {
	for _, scenario := range []string{"wrong echo", "wrong go", "negative delay", "excessive delay", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			c, p := lifecycleCoordinator(t)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			a := &iceAttempt{ctx: ctx, ready: p.ready, events: make(chan iceSignalMessage, 4), failed: make(chan error, 1)}
			done := make(chan error, 1)
			go func() { done <- p.startNATPunch(ctx, a, 1, 1) }()
			probe := (<-c.sink.messages).Punch
			token := probe.Nonce
			if scenario == "wrong echo" {
				token = "wrong"
			}
			a.events <- iceSignalMessage{Punch: &natPunchSignal{Kind: "start_echo", Round: 1, Trial: 1, Nonce: token}}
			if scenario != "wrong echo" {
				<-c.sink.messages
				goSignal := &natPunchSignal{Kind: "go", Round: 1, Trial: 1, Nonce: token}
				switch scenario {
				case "wrong go":
					goSignal.Nonce = "wrong"
				case "negative delay":
					goSignal.DelayMS = -1
				case "excessive delay":
					goSignal.DelayMS = 5001
				case "cancel":
					goSignal.DelayMS = 5000
				}
				a.events <- iceSignalMessage{Punch: goSignal}
				if scenario == "cancel" {
					cancel()
				}
			}
			if err := <-done; err == nil || scenario == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
}
