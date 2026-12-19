// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

type fixtureRequest struct {
	source netip.AddrPort
	id     [stun.TransactionIDSize]byte
}

func stunFixture(t *testing.T, reply func(int, *stun.Message, *net.UDPAddr, *net.UDPConn)) (netip.AddrPort, <-chan fixtureRequest) {
	t.Helper()
	server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	requests := make(chan fixtureRequest, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 2048)
		for index := 0; ; index++ {
			n, source, err := server.ReadFromUDP(buf)
			if err != nil {
				return
			}
			request := &stun.Message{Raw: append([]byte(nil), buf[:n]...)}
			if err := request.Decode(); err != nil || request.Type != stun.BindingRequest {
				t.Errorf("unexpected request: %v, %v", request.Type, err)
				return
			}
			select {
			case requests <- fixtureRequest{source: source.AddrPort(), id: request.TransactionID}:
			default:
				t.Error("too many requests")
				return
			}
			reply(index, request, source, server)
		}
	}()
	t.Cleanup(func() {
		_ = server.Close()
		<-done
	})
	return server.LocalAddr().(*net.UDPAddr).AddrPort(), requests
}

func sendMapping(t *testing.T, server *net.UDPConn, source *net.UDPAddr, request *stun.Message, mapped netip.AddrPort, legacy bool) {
	t.Helper()
	var address stun.Setter = stun.XORMappedAddress{IP: net.IP(mapped.Addr().AsSlice()), Port: int(mapped.Port())}
	if legacy {
		address = &stun.MappedAddress{IP: net.IP(mapped.Addr().AsSlice()), Port: int(mapped.Port())}
	}
	response := stun.MustBuild(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingSuccess, address)
	if _, err := server.WriteToUDP(response.Raw, source); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func checkRequests(t *testing.T, requests <-chan fixtureRequest, want int) {
	t.Helper()
	if len(requests) != want {
		t.Fatalf("sent %d requests, want %d (one per sample)", len(requests), want)
	}
	seen := make(map[[stun.TransactionIDSize]byte]bool)
	var local netip.AddrPort
	for index := 0; index < want; index++ {
		request := <-requests
		if index == 0 {
			local = request.source
		}
		if request.source != local {
			t.Fatalf("local endpoint changed: %s != %s", request.source, local)
		}
		if seen[request.id] {
			t.Fatal("transaction ID reused")
		}
		seen[request.id] = true
	}
}

type observedExchangeConn struct {
	net.Conn
	writes, closes atomic.Int32
}

func (c *observedExchangeConn) Write(data []byte) (int, error) {
	if c.closes.Load() != 0 {
		return 0, errors.New("socket was closed before retry")
	}
	c.writes.Add(1)
	return c.Conn.Write(data)
}

func (c *observedExchangeConn) Close() error {
	c.closes.Add(1)
	return c.Conn.Close()
}

func TestExchangeRetriesKeepSocketUntilRoundEnds(t *testing.T) {
	mapped := netip.MustParseAddrPort("203.0.113.1:42000")
	endpoint, requests := stunFixture(t, func(index int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
		if index == 2 {
			sendMapping(t, server, source, request, mapped, false)
		}
	})
	conn, err := net.DialUDP("udp4", nil, net.UDPAddrFromAddrPort(endpoint))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	observed := &observedExchangeConn{Conn: conn}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	result := exchange(ctx, observed, &socketState{}, 25*time.Millisecond, 2)
	if !isTimeout(result.primaryErr) || result.recoveryErr != nil || result.recovery.mapped != mapped || result.attempts != 3 {
		t.Fatalf("incorrect recovery result: %+v", result)
	}
	if observed.writes.Load() != 3 || observed.closes.Load() != 1 {
		t.Fatalf("socket was not kept for the complete round: writes=%d, closes=%d", observed.writes.Load(), observed.closes.Load())
	}
	probe, err := net.ListenUDP("udp4", conn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatalf("socket was not released after the round: %v", err)
	}
	_ = probe.Close()
	checkRequests(t, requests, 3)
}

func TestSessionMappingChangesAndLoss(t *testing.T) {
	mappings := []netip.AddrPort{
		netip.MustParseAddrPort("203.0.113.1:41000"),
		netip.MustParseAddrPort("203.0.113.1:41000"),
		netip.MustParseAddrPort("203.0.113.1:41001"),
		netip.MustParseAddrPort("203.0.113.2:41001"),
		netip.MustParseAddrPort("203.0.113.1:41002"),
		{}, // An unanswered request still refreshes the NAT: discard the baseline.
		netip.MustParseAddrPort("203.0.113.1:42000"),
	}
	endpoint, requests := stunFixture(t, func(index int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
		if index >= len(mappings) || !mappings[index].IsValid() {
			return
		}
		if index == 2 {
			stale := stun.MustBuild(stun.TransactionID, stun.BindingRequest)
			sendMapping(t, server, source, stale, netip.MustParseAddrPort("203.0.113.1:9999"), false)
		}
		sendMapping(t, server, source, request, mappings[index], index == 6)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	plan := intervalPlan{values: []time.Duration{15 * time.Millisecond, 25 * time.Millisecond}}
	var samples []event
	var totals *summary
	err := session(ctx, endpoint, options{plan: plan, count: 6, timeout: 50 * time.Millisecond}, func(e event) error {
		if e.Kind == "sample" {
			samples = append(samples, e)
		}
		if e.Kind == "summary" {
			totals = e.Summary
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	statuses := []string{"baseline", "same_mapping", "port_changed", "ip_changed", "ip_and_port_changed", "timeout", "baseline_reset"}
	if len(samples) != len(statuses) {
		t.Fatalf("got %d samples, want %d", len(samples), len(statuses))
	}
	for index, sample := range samples {
		if sample.Status != statuses[index] {
			t.Fatalf("sample %d: %+v, want status %s", index, sample, statuses[index])
		}
		if index > 0 {
			idle, err := time.ParseDuration(sample.Idle)
			if err != nil || idle < plan.next(index-1) {
				t.Fatalf("sample %d did not stay silent for its interval: %+v", index, sample)
			}
		}
		if mappings[index].IsValid() && sample.Mapped != mappings[index].String() {
			t.Fatalf("sample %d accepted the wrong mapping: %+v", index, sample)
		}
	}
	if samples[6].Previous != "" || samples[6].PortChanged || samples[6].IPChanged {
		t.Fatalf("comparison crossed an unanswered request: %+v", samples[6])
	}
	if totals == nil || totals.Samples != 7 || totals.SameMapping != 1 || totals.SameIPPortChanges != 1 || totals.IPChanges != 2 || totals.Timeouts != 1 || totals.Errors != 0 {
		t.Fatalf("incorrect evidence summary: %+v", totals)
	}
	checkRequests(t, requests, 7)
}

func TestSessionInitialFailureReportsLastAttempt(t *testing.T) {
	for _, tc := range []struct {
		name        string
		retries     int
		status      string
		serverError bool
	}{
		{"single", 0, "timeout", false},
		{"all_timeouts", 2, "timeout", false},
		{"last_server_error", 2, "error", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint, requests := stunFixture(t, func(index int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
				if tc.serverError && index == 2 {
					response := stun.MustBuild(stun.NewTransactionIDSetter(request.TransactionID), stun.BindingError, stun.CodeServerError)
					if _, err := server.WriteToUDP(response.Raw, source); err != nil {
						t.Errorf("write error response: %v", err)
					}
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var output strings.Builder
			var sample event
			var totals *summary
			err := session(ctx, endpoint, options{plan: intervalPlan{values: []time.Duration{time.Hour}}, retries: tc.retries, timeout: 25 * time.Millisecond}, func(e event) error {
				if e.Kind == "sample" {
					sample = e
				}
				if e.Kind == "summary" {
					totals = e.Summary
				}
				return printEvent(&output, e)
			})
			if err == nil || sample.Status != tc.status || sample.Error == "" || sample.Attempts != tc.retries+1 {
				t.Fatalf("incorrect final failure: %+v, %v", sample, err)
			}
			if strings.Count(output.String(), "#1 ") != 1 || strings.Contains(output.String(), "补发") {
				t.Fatalf("intermediate attempts produced messages: %s", output.String())
			}
			if tc.serverError && (!strings.Contains(sample.Error, "500") || !strings.Contains(err.Error(), "500")) {
				t.Fatalf("reported the first timeout instead of the last error: %+v, %v", sample, err)
			}
			if totals == nil || totals.Samples != 1 || totals.Recovered != 0 ||
				(tc.status == "timeout" && totals.Timeouts != 1) || (tc.status == "error" && (totals.Timeouts != 0 || totals.Errors != 1)) {
				t.Fatalf("incorrect final-failure summary: %+v", totals)
			}
			checkRequests(t, requests, tc.retries+1)
		})
	}
}

func TestSessionRebindsSamePort(t *testing.T) {
	mapped := netip.MustParseAddrPort("203.0.113.1:41000")
	endpoint, requests := stunFixture(t, func(_ int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
		sendMapping(t, server, source, request, mapped, false)
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var local netip.AddrPort
	checked := 0
	err := session(ctx, endpoint, options{plan: intervalPlan{values: []time.Duration{15 * time.Millisecond}}, count: 2, timeout: 200 * time.Millisecond}, func(e event) error {
		if e.Kind == "start" {
			local = netip.MustParseAddrPort(e.LocalSocket)
		}
		if e.Kind == "sample" || e.Kind == "wait" {
			// Binding the same endpoint here proves the previous socket was
			// closed before reporting the result or entering the idle interval.
			probe, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(local))
			if err != nil {
				t.Fatalf("local port remained open between sends: %v", err)
			}
			_ = probe.Close()
			checked++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked != 5 {
		t.Fatalf("checked %d closed-port stages, want 5", checked)
	}
	checkRequests(t, requests, 3)
}

func TestSessionOccupiedPortDoesNotChooseAnother(t *testing.T) {
	endpoint, requests := stunFixture(t, func(_ int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
		sendMapping(t, server, source, request, netip.MustParseAddrPort("203.0.113.1:41000"), false)
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var local netip.AddrPort
	var occupied *net.UDPConn
	t.Cleanup(func() {
		if occupied != nil {
			_ = occupied.Close()
		}
	})
	err := session(ctx, endpoint, options{plan: intervalPlan{values: []time.Duration{15 * time.Millisecond}}, count: 1, retries: 2, timeout: 200 * time.Millisecond}, func(e event) error {
		if e.Kind == "start" {
			local = netip.MustParseAddrPort(e.LocalSocket)
		}
		if e.Kind == "wait" {
			var err error
			occupied, err = net.ListenUDP("udp4", net.UDPAddrFromAddrPort(local))
			if err != nil {
				t.Fatal(err)
			}
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "绑定本机 UDP") {
		t.Fatalf("occupied port did not stop the session: %v", err)
	}
	checkRequests(t, requests, 1)
}

func TestSessionCancellation(t *testing.T) {
	for _, stage := range []string{"idle", "response"} {
		t.Run(stage, func(t *testing.T) {
			endpoint, requests := stunFixture(t, func(_ int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
				if stage == "idle" {
					sendMapping(t, server, source, request, netip.MustParseAddrPort("203.0.113.1:41000"), false)
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			err := session(ctx, endpoint, options{plan: intervalPlan{values: []time.Duration{time.Hour}}, count: 1, timeout: time.Second}, func(event) error { return nil })
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("cancellation did not interrupt %s: %v", stage, err)
			}
			if len(requests) != 1 {
				t.Fatalf("sent %d requests, want 1", len(requests))
			}
			local := (<-requests).source
			probe, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(local))
			if err != nil {
				t.Fatalf("socket was not closed on cancellation: %v", err)
			}
			_ = probe.Close()
		})
	}
}

func TestSessionRecoveryRebindsAndResetsBaseline(t *testing.T) {
	a := netip.MustParseAddrPort("203.0.113.1:41000")
	b := netip.MustParseAddrPort("203.0.113.1:42000")
	for _, tc := range []struct {
		name     string
		mappings []netip.AddrPort
		statuses []string
	}{
		{"initial", []netip.AddrPort{{}, {}, b, b}, []string{"recovered", "same_mapping"}},
		{"later", []netip.AddrPort{a, {}, {}, b, b}, []string{"baseline", "recovered", "same_mapping"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint, requests := stunFixture(t, func(index int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
				if index < len(tc.mappings) && tc.mappings[index].IsValid() {
					sendMapping(t, server, source, request, tc.mappings[index], false)
				}
			})
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var samples []event
			var totals *summary
			var output strings.Builder
			err := session(ctx, endpoint, options{plan: intervalPlan{values: []time.Duration{15 * time.Millisecond}}, count: len(tc.statuses) - 1, retries: 2, timeout: 25 * time.Millisecond}, func(e event) error {
				if e.Kind == "sample" {
					samples = append(samples, e)
				}
				if e.Kind == "summary" {
					totals = e.Summary
				}
				return printEvent(&output, e)
			})
			if err != nil || len(samples) != len(tc.statuses) {
				t.Fatalf("recovery did not continue sampling: %+v, %v", samples, err)
			}
			for index, sample := range samples {
				if sample.Status != tc.statuses[index] {
					t.Fatalf("sample %d: %+v, want %s", index, sample, tc.statuses[index])
				}
				if sample.Status == "recovered" {
					if sample.Attempts != 3 || sample.Previous != "" || sample.PortChanged || sample.IPChanged || sample.Mapped != b.String() || sample.RecoveryRTT == "" || sample.Error != "" {
						t.Fatalf("recovery was treated as idle-time evidence: %+v", sample)
					}
				} else if sample.Attempts != 1 {
					t.Fatalf("unexpected extra send: %+v", sample)
				}
			}
			if samples[len(samples)-1].Previous != b.String() || totals == nil || totals.Recovered != 1 || totals.Timeouts != 0 || totals.SameMapping != 1 || totals.SameIPPortChanges != 0 || totals.MinPortChangeIdle != "" {
				t.Fatalf("invalid recovered baseline or summary: %+v, %+v", samples, totals)
			}
			if strings.Contains(output.String(), "补发") || strings.Contains(output.String(), "发送次数") || strings.Contains(output.String(), "超时（") {
				t.Fatalf("successful recovery produced retry or failure messages: %s", output.String())
			}
			checkRequests(t, requests, len(tc.mappings))
		})
	}
}

func TestSessionRefinesMappingExpiry(t *testing.T) {
	mappings := []netip.AddrPort{
		netip.MustParseAddrPort("203.0.113.1:41000"),
		netip.MustParseAddrPort("203.0.113.1:41000"),
		netip.MustParseAddrPort("203.0.113.1:41001"),
		netip.MustParseAddrPort("203.0.113.1:41001"),
		netip.MustParseAddrPort("203.0.113.1:41002"),
		netip.MustParseAddrPort("203.0.113.1:41002"),
		netip.MustParseAddrPort("203.0.113.1:41003"),
	}
	endpoint, requests := stunFixture(t, func(index int, request *stun.Message, source *net.UDPAddr, server *net.UDPConn) {
		if index < len(mappings) {
			sendMapping(t, server, source, request, mappings[index], false)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	plan := intervalPlan{values: []time.Duration{40 * time.Millisecond, 200 * time.Millisecond}}
	var samples, waits []event
	var estimates []*expiryEstimate
	var totals *summary
	var output strings.Builder
	err := session(ctx, endpoint, options{plan: plan, count: 6, timeout: 200 * time.Millisecond}, func(e event) error {
		switch e.Kind {
		case "sample":
			samples = append(samples, e)
		case "wait":
			waits = append(waits, e)
		case "estimate":
			estimates = append(estimates, e.Estimate)
		case "summary":
			totals = e.Summary
		}
		return printEvent(&output, e)
	})
	if err != nil || len(samples) != 7 || len(waits) != 6 || len(estimates) != 4 {
		t.Fatalf("incorrect refinement sequence: samples=%+v, waits=%+v, estimates=%+v, err=%v", samples, waits, estimates, err)
	}
	for step := 1; step <= maxRefinementSteps; step++ {
		wait := waits[step+1]
		before := estimates[step-1]
		lower, _ := time.ParseDuration(before.LowerIdle)
		upper, _ := time.ParseDuration(before.UpperIdle)
		planned, err := time.ParseDuration(wait.PlannedIdle)
		delta := planned - (lower + (upper-lower)/2)
		if err != nil || delta < -time.Microsecond || delta > time.Microsecond || wait.RefinementStep != step || samples[step+2].RefinementStep != step {
			t.Fatalf("step %d did not bisect the observed interval: before=%+v, wait=%+v", step, before, wait)
		}
	}
	estimate := estimates[3]
	if estimate.Status != "complete" || estimate.Steps != 3 || estimate.LowerIdle != samples[5].Idle || estimate.UpperIdle != samples[4].Idle {
		t.Fatalf("estimate did not use actual primary idle times: estimate=%+v, samples=%+v", estimate, samples)
	}
	if waits[5].RefinementStep != 0 || waits[5].PlannedIdle != plan.next(5).String() || totals == nil || totals.Samples != 7 || totals.ExpiryEstimate == nil || *totals.ExpiryEstimate != *estimate {
		t.Fatalf("refinement did not stop at three or respect count: waits=%+v, summary=%+v", waits, totals)
	}
	if !strings.Contains(output.String(), "区间细分 3/3") || !strings.Contains(output.String(), "细分结束，3/3 次") {
		t.Fatalf("missing refinement output: %s", output.String())
	}
	checkRequests(t, requests, 7)
}

func TestIdleRefinement(t *testing.T) {
	mapped := netip.MustParseAddrPort("203.0.113.1:41000")
	seed := func() *idleRefinement {
		r := &idleRefinement{}
		r.observe("same_mapping", mapped, 10*time.Second, false)
		r.observe("port_changed", mapped, 30*time.Second, false)
		return r
	}
	t.Run("unknown_samples_use_budget_without_narrowing", func(t *testing.T) {
		r := seed()
		for index, status := range []string{"recovered", "timeout", "baseline_reset"} {
			if next, active := r.next(); !active || next != 20*time.Second {
				t.Fatalf("unknown sample changed the next interval: %v, %v", next, active)
			}
			r.observe(status, mapped, 20*time.Second, true)
			if r.lower != 10*time.Second || r.upper != 30*time.Second || r.steps != index+1 {
				t.Fatalf("unknown sample narrowed the interval: %+v", r)
			}
		}
		if _, active := r.next(); active || r.estimate().Status != "complete" {
			t.Fatalf("unknown samples exceeded the three-step budget: %+v", r)
		}
	})
	t.Run("actual_idle", func(t *testing.T) {
		r := seed()
		r.observe("same_mapping", mapped, 21*time.Second, true)
		if next, active := r.next(); !active || next != 25500*time.Millisecond {
			t.Fatalf("did not bisect actual bounds: %+v, next=%v", r, next)
		}
		r.observe("port_changed", mapped, 26*time.Second, true)
		if next, active := r.next(); !active || next != 23500*time.Millisecond {
			t.Fatalf("did not update the upper bound: %+v, next=%v", r, next)
		}
	})
	for _, tc := range []struct {
		name, status string
		mapped       netip.AddrPort
		idle         time.Duration
	}{
		{"ip_change_during_recovery", "recovered", netip.MustParseAddrPort("203.0.113.2:41000"), 20 * time.Second},
		{"same_above_upper", "same_mapping", mapped, 31 * time.Second},
		{"change_below_lower", "port_changed", mapped, 9 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := seed()
			r.observe(tc.status, tc.mapped, tc.idle, true)
			e := r.estimate()
			if _, active := r.next(); active || e.Status != "inconclusive" || e.LowerIdle != "" || e.UpperIdle != "" {
				t.Fatalf("incompatible evidence produced a range: %+v", e)
			}
		})
	}
	t.Run("no_shorter_sample", func(t *testing.T) {
		r := &idleRefinement{}
		r.observe("port_changed", mapped, 10*time.Second, false)
		if next, active := r.next(); !active || next != 5*time.Second || r.estimate().LowerIdle != "0s" {
			t.Fatalf("did not refine the first changed interval: %+v", r)
		}
	})
	t.Run("initial_conflict", func(t *testing.T) {
		r := &idleRefinement{}
		r.observe("same_mapping", mapped, 30*time.Second, false)
		r.observe("port_changed", mapped, 20*time.Second, false)
		if _, active := r.next(); active || r.estimate().Status != "inconclusive" {
			t.Fatalf("conflicting initial observations produced a range: %+v", r)
		}
	})
}

func TestOptions(t *testing.T) {
	for _, args := range [][]string{
		{"-intervals", ""}, {"-intervals", "0s"}, {"-intervals", "1s,-1s"},
		{"-random", "1s"}, {"-random", "2s:1s"}, {"-random", "0s:1s"},
		{"-random", "1s:2s", "-intervals", "1s"}, {"-count", "-1"}, {"-timeout", "0s"},
		{"-retries", "-1"},
		{"-stun", "turn:127.0.0.1:3478"}, {"-stun", "127.0.0.1:65536"}, {"-bind", "[::1]:12345"},
	} {
		if _, err := parseOptions(args, io.Discard); err == nil {
			t.Errorf("accepted invalid options: %v", args)
		}
	}
	o, err := parseOptions([]string{"-stun", "127.0.0.1", "-bind", "127.0.0.1:12345", "-intervals", "20s,5s", "-count", "3"}, io.Discard)
	if err != nil || o.server.Port != 3478 || o.bind.Port() != 12345 || o.count != 3 || o.retries != 2 || o.plan.next(2) != 20*time.Second {
		t.Fatalf("custom intervals and fixed local port: %+v, %v", o, err)
	}
	o, err = parseOptions([]string{"-random", "10s:11s"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if interval := o.plan.next(0); interval < 10*time.Second || interval > 11*time.Second {
		t.Fatalf("random interval outside requested range: %s", interval)
	}
}
