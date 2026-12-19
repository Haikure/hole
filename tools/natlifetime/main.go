// SPDX-License-Identifier: GPL-3.0-only
//
// natlifetime observes mapping changes while reopening the same UDP local endpoint.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/pion/stun/v4"
)

const (
	defaultIntervals   = "5s,10s,20s,30s,45s,1m,90s,2m,3m,5m"
	maxRefinementSteps = 3
)

type intervalPlan struct {
	values   []time.Duration
	min, max time.Duration
}

func (p intervalPlan) next(index int) time.Duration {
	if len(p.values) != 0 {
		return p.values[index%len(p.values)]
	}
	return p.min + time.Duration(rand.Int64N(int64(p.max-p.min)+1))
}

type options struct {
	server  *stun.URI
	bind    netip.AddrPort
	plan    intervalPlan
	count   int
	retries int
	timeout time.Duration
	json    bool
}

func parseOptions(args []string, help io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("natlifetime", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	server := fs.String("stun", "stun.cloudflare.com:3478", "唯一的 UDP STUN 目标，域名只解析一次")
	bind := fs.String("bind", "0.0.0.0:0", "本机绑定 IPv4:端口，0 表示首次自动选择，随后关闭并重绑同一地址")
	intervals := fs.String("intervals", defaultIntervals, "逗号分隔的静默间隔，按顺序循环")
	randomRange := fs.String("random", "", "随机静默间隔范围，例如 10s:3m；与 -intervals 互斥")
	fs.IntVar(&o.count, "count", 0, "初始映射之后的采样次数（含区间细分），0 表示持续到 Ctrl+C")
	fs.IntVar(&o.retries, "retries", 2, "首发超时后恢复基准的最大补发次数，补发结果不判断空闲过期")
	fs.DurationVar(&o.timeout, "timeout", 3*time.Second, "DNS 超时 / 每次发送的响应超时")
	fs.BoolVar(&o.json, "json", false, "逐行输出 JSON 事件（JSON Lines）")
	fs.Usage = func() {
		fmt.Fprintln(help, "用法：natlifetime [参数]\n每轮 STUN 采样后关闭 UDP socket，下次重绑相同本机 IP:端口，目标 STUN 地址保持固定。\n首次同公网 IP 的端口变化后，最多进行 3 次区间细分。")
		fs.SetOutput(help)
		fs.PrintDefaults()
		fs.SetOutput(io.Discard)
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() != 0 {
		return o, fmt.Errorf("不支持位置参数：%s", strings.Join(fs.Args(), " "))
	}
	if o.count < 0 || o.retries < 0 || o.timeout <= 0 {
		return o, errors.New("-count、-retries 必须不小于零，-timeout 必须大于零")
	}
	intervalsExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "intervals" {
			intervalsExplicit = true
		}
	})
	if *randomRange != "" {
		if intervalsExplicit {
			return o, errors.New("-random 与 -intervals 不能同时指定")
		}
		parts := strings.Split(*randomRange, ":")
		if len(parts) != 2 {
			return o, errors.New("-random 格式为 最短时长:最长时长，例如 10s:3m")
		}
		var err error
		if o.plan.min, err = positiveDuration(parts[0]); err != nil {
			return o, err
		}
		if o.plan.max, err = positiveDuration(parts[1]); err != nil {
			return o, err
		}
		if o.plan.max < o.plan.min {
			return o, errors.New("-random 最长时长必须不小于最短时长")
		}
	} else {
		for _, raw := range strings.Split(*intervals, ",") {
			value, err := positiveDuration(raw)
			if err != nil {
				return o, err
			}
			o.plan.values = append(o.plan.values, value)
		}
	}
	var err error
	if o.bind, err = netip.ParseAddrPort(*bind); err != nil || !o.bind.Addr().Is4() {
		return o, errors.New("-bind 必须是本机 IPv4:端口，例如 0.0.0.0:12345")
	}
	raw := strings.TrimSpace(*server)
	if !strings.HasPrefix(raw, "stun:") && !strings.HasPrefix(raw, "stuns:") &&
		!strings.HasPrefix(raw, "turn:") && !strings.HasPrefix(raw, "turns:") {
		raw = "stun:" + raw
	}
	if o.server, err = stun.ParseURI(raw); err != nil {
		return o, fmt.Errorf("STUN 地址无效：%w", err)
	}
	if o.server.Scheme != stun.SchemeTypeSTUN || o.server.Proto != stun.ProtoTypeUDP || o.server.Port < 1 || o.server.Port > 65535 {
		return o, errors.New("-stun 必须是 UDP STUN 地址，端口范围为 1–65535")
	}
	return o, nil
}

func positiveDuration(raw string) (time.Duration, error) {
	value, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("无效的正时长 %q，例如 30s、1m 或 90s", raw)
	}
	return value, nil
}

func resolveEndpoint(ctx context.Context, server *stun.URI) (netip.AddrPort, error) {
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", server.Host)
	if err != nil {
		return netip.AddrPort{}, err
	}
	for _, ip := range ips {
		if ip.Is4() && !ip.IsUnspecified() && !ip.IsMulticast() {
			return netip.AddrPortFrom(ip, uint16(server.Port)), nil
		}
	}
	return netip.AddrPort{}, errors.New("STUN 目标没有可用的 IPv4 地址")
}

type socketState struct {
	lastActivity time.Time
	lastSent     time.Time
}

type measurement struct {
	sentAt    time.Time
	mapped    netip.AddrPort
	idle, gap time.Duration
	rtt       time.Duration
}

// The socket is closed throughout this wait; incoming traffic cannot be observed.
func waitInterval(ctx context.Context, state *socketState, interval time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	wait := time.Until(state.lastActivity.Add(interval))
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// binding sends exactly one request with a fresh transaction ID. Recovery
// attempts are separate, so they cannot be mistaken for idle-time evidence.
func binding(ctx context.Context, conn net.Conn, state *socketState, timeout time.Duration) (measurement, error) {
	var result measurement
	if err := ctx.Err(); err != nil {
		return result, err
	}
	request, err := stun.Build(stun.TransactionID, stun.BindingRequest)
	if err != nil {
		return result, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	result.sentAt = time.Now()
	if !state.lastActivity.IsZero() {
		result.idle = result.sentAt.Sub(state.lastActivity)
		result.gap = result.sentAt.Sub(state.lastSent)
	}
	// Even an unanswered outgoing request may create or refresh the mapping.
	state.lastActivity, state.lastSent = result.sentAt, result.sentAt
	if n, err := conn.Write(request.Raw); err != nil {
		return result, err
	} else if n != len(request.Raw) {
		return result, io.ErrShortWrite
	}
	buf := make([]byte, 2048)
	for {
		n, err := conn.Read(buf)
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		if err != nil {
			return result, err
		}
		receivedAt := time.Now()
		state.lastActivity = receivedAt
		response := &stun.Message{Raw: buf[:n]}
		if response.Decode() != nil || response.TransactionID != request.TransactionID {
			continue
		}
		if response.Type == stun.BindingError {
			var code stun.ErrorCodeAttribute
			if err := code.GetFrom(response); err == nil {
				return result, fmt.Errorf("STUN 错误响应：%s", code.String())
			}
			return result, errors.New("STUN 返回 Binding Error")
		}
		if response.Type != stun.BindingSuccess {
			continue
		}
		result.mapped, err = mappedAddress(response)
		if err != nil {
			return result, err
		}
		result.rtt = receivedAt.Sub(result.sentAt)
		return result, nil
	}
}

func mappedAddress(response *stun.Message) (netip.AddrPort, error) {
	var mapped stun.XORMappedAddress
	if err := mapped.GetFrom(response); err != nil {
		if !errors.Is(err, stun.ErrAttributeNotFound) {
			return netip.AddrPort{}, fmt.Errorf("无效的 XOR-MAPPED-ADDRESS：%w", err)
		}
		var legacy stun.MappedAddress
		if err := legacy.GetFrom(response); err != nil {
			return netip.AddrPort{}, fmt.Errorf("响应缺少映射地址：%w", err)
		}
		mapped.IP, mapped.Port = legacy.IP, legacy.Port
	}
	ip, ok := netip.AddrFromSlice(mapped.IP)
	ip = ip.Unmap()
	if !ok || !ip.Is4() || ip.IsUnspecified() || ip.IsMulticast() || mapped.Port < 1 || mapped.Port > 65535 {
		return netip.AddrPort{}, errors.New("响应没有有效的 IPv4 映射地址和端口")
	}
	return netip.AddrPortFrom(ip, uint16(mapped.Port)), nil
}

type expiryEstimate struct {
	PublicIP  string `json:"public_ip"`
	LowerIdle string `json:"lower_idle,omitempty"`
	UpperIdle string `json:"upper_idle,omitempty"`
	Steps     int    `json:"steps"`
	Status    string `json:"status"`
}

type idleRefinement struct {
	same, lower, upper time.Duration
	ip                 netip.Addr
	steps              int
	started, invalid   bool
}

func (r *idleRefinement) next() (time.Duration, bool) {
	if !r.started || r.invalid || r.steps >= maxRefinementSteps || r.upper-r.lower <= time.Nanosecond {
		return 0, false
	}
	return r.lower + (r.upper-r.lower)/2, true
}

// Only primary responses provide idle-time evidence. Unknown rounds still use
// one refinement step so packet loss cannot cause unbounded extra probing.
func (r *idleRefinement) observe(status string, mapped netip.AddrPort, idle time.Duration, refining bool) bool {
	if !r.started {
		switch status {
		case "same_mapping":
			if idle > r.same {
				r.same = idle
			}
		case "port_changed":
			r.lower, r.upper, r.ip = r.same, idle, mapped.Addr()
			r.started, r.invalid = true, r.lower >= r.upper
			return true
		default:
			r.same = 0
		}
		return false
	}
	if !refining {
		return false
	}
	r.steps++
	if mapped.IsValid() && mapped.Addr() != r.ip {
		r.invalid = true
		return true
	}
	switch status {
	case "same_mapping":
		if idle >= r.upper {
			r.invalid = true
		} else if idle > r.lower {
			r.lower = idle
		}
	case "port_changed":
		if idle <= r.lower {
			r.invalid = true
		} else if idle < r.upper {
			r.upper = idle
		}
	}
	return true
}

func (r *idleRefinement) estimate() *expiryEstimate {
	if !r.started {
		return nil
	}
	e := &expiryEstimate{PublicIP: r.ip.String(), Steps: r.steps, Status: "complete"}
	if r.invalid {
		e.Status = "inconclusive"
		return e
	}
	e.LowerIdle, e.UpperIdle = durationText(r.lower), durationText(r.upper)
	if _, active := r.next(); active {
		e.Status = "refining"
	}
	return e
}

type summary struct {
	Samples             int             `json:"samples"`
	SameMapping         int             `json:"same_mapping"`
	SameIPPortChanges   int             `json:"same_ip_port_changes"`
	IPChanges           int             `json:"ip_changes"`
	Timeouts            int             `json:"timeouts"`
	Recovered           int             `json:"recovered"`
	Errors              int             `json:"errors"`
	MaxSameMappingIdle  string          `json:"max_same_mapping_idle,omitempty"`
	MinPortChangeIdle   string          `json:"min_same_ip_port_change_idle,omitempty"`
	ExpiryEstimate      *expiryEstimate `json:"expiry_estimate,omitempty"`
	maxSame, minChanged time.Duration
}

type event struct {
	Kind           string          `json:"event"`
	At             string          `json:"at"`
	Sample         int             `json:"sample,omitempty"`
	Attempts       int             `json:"attempts,omitempty"`
	RefinementStep int             `json:"refinement_step,omitempty"`
	LocalSocket    string          `json:"local_socket,omitempty"`
	STUNServer     string          `json:"stun_server,omitempty"`
	STUNEndpoint   string          `json:"stun_endpoint,omitempty"`
	PlannedIdle    string          `json:"planned_idle,omitempty"`
	Idle           string          `json:"idle,omitempty"`
	SendGap        string          `json:"send_gap,omitempty"`
	RTT            string          `json:"rtt,omitempty"`
	RecoveryRTT    string          `json:"recovery_rtt,omitempty"`
	Previous       string          `json:"previous_mapping,omitempty"`
	Mapped         string          `json:"mapped_address,omitempty"`
	Status         string          `json:"status,omitempty"`
	IPChanged      bool            `json:"ip_changed,omitempty"`
	PortChanged    bool            `json:"port_changed,omitempty"`
	Error          string          `json:"error,omitempty"`
	Summary        *summary        `json:"summary,omitempty"`
	Estimate       *expiryEstimate `json:"expiry_estimate,omitempty"`
}

func classify(previous, current netip.AddrPort) string {
	if !previous.IsValid() {
		return "baseline_reset"
	}
	ipChanged, portChanged := previous.Addr() != current.Addr(), previous.Port() != current.Port()
	switch {
	case ipChanged && portChanged:
		return "ip_and_port_changed"
	case ipChanged:
		return "ip_changed"
	case portChanged:
		return "port_changed"
	default:
		return "same_mapping"
	}
}

func (s *summary) add(e event, idle time.Duration) {
	s.Samples++
	switch e.Status {
	case "same_mapping":
		s.SameMapping++
		if idle > s.maxSame {
			s.maxSame = idle
			s.MaxSameMappingIdle = durationText(idle)
		}
	case "port_changed":
		s.SameIPPortChanges++
		if s.minChanged == 0 || idle < s.minChanged {
			s.minChanged = idle
			s.MinPortChangeIdle = durationText(idle)
		}
	case "ip_changed", "ip_and_port_changed":
		s.IPChanges++
	case "timeout":
		s.Timeouts++
	case "recovered":
		s.Recovered++
	case "error":
		s.Errors++
	}
}

func durationText(value time.Duration) string {
	return value.Round(time.Microsecond).String()
}

func localTime(value time.Time) string {
	return value.In(time.Local).Format(time.DateTime)
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

type exchangeResult struct {
	primary, recovery       measurement
	primaryErr, recoveryErr error
	attempts                int
}

// exchange keeps one socket for the entire round, including recovery attempts,
// and closes it before reporting the result or waiting for the next round.
func exchange(ctx context.Context, conn net.Conn, state *socketState, timeout time.Duration, retries int) (result exchangeResult) {
	closed := make(chan struct{})
	stopClose := context.AfterFunc(ctx, func() {
		_ = conn.Close()
		close(closed)
	})
	defer func() {
		if !stopClose() {
			<-closed
		} else if err := conn.Close(); err != nil {
			closeErr := fmt.Errorf("关闭 UDP socket 失败：%w", err)
			if result.attempts > 1 && result.recoveryErr == nil {
				result.recoveryErr = closeErr
			} else if result.primaryErr == nil {
				result.primaryErr = closeErr
			}
		}
	}()
	result.primary, result.primaryErr = binding(ctx, conn, state, timeout)
	result.attempts = 1
	if isTimeout(result.primaryErr) {
		for result.attempts <= retries && ctx.Err() == nil {
			result.recovery, result.recoveryErr = binding(ctx, conn, state, timeout)
			result.attempts++
			if result.recoveryErr == nil || !isTimeout(result.recoveryErr) {
				break
			}
		}
	}
	return result
}

func session(ctx context.Context, endpoint netip.AddrPort, o options, emit func(event) error) (resultErr error) {
	bind := o.bind
	if !bind.IsValid() {
		bind = netip.AddrPortFrom(netip.IPv4Unspecified(), 0)
	}
	dialer := net.Dialer{LocalAddr: net.UDPAddrFromAddrPort(bind), Timeout: o.timeout}
	var selected netip.AddrPort
	var state socketState
	send := func() exchangeResult {
		conn, err := dialer.DialContext(ctx, "udp4", endpoint.String())
		if err != nil {
			return exchangeResult{primaryErr: fmt.Errorf("绑定本机 UDP %s 失败：%w", dialer.LocalAddr, err), attempts: 1}
		}
		local := conn.LocalAddr().(*net.UDPAddr).AddrPort()
		if !selected.IsValid() {
			selected = local
			dialer.LocalAddr = net.UDPAddrFromAddrPort(selected)
			server := endpoint.String()
			if o.server != nil {
				server = o.server.String()
			}
			if err := emit(event{Kind: "start", At: localTime(time.Now()), LocalSocket: selected.String(), STUNServer: server, STUNEndpoint: endpoint.String()}); err != nil {
				_ = conn.Close()
				return exchangeResult{primaryErr: err, attempts: 1}
			}
		} else if local != selected {
			_ = conn.Close()
			return exchangeResult{primaryErr: fmt.Errorf("本机 UDP 地址发生变化：%s → %s", selected, local), attempts: 1}
		}
		return exchange(ctx, conn, &state, o.timeout, o.retries)
	}
	var totals summary
	var refinement idleRefinement
	defer func() {
		if err := emit(event{Kind: "summary", At: localTime(time.Now()), Summary: &totals}); resultErr == nil {
			resultErr = err
		}
	}()
	var previous netip.AddrPort
	for index := 0; ; index++ {
		var interval time.Duration
		var refinementStep int
		if index > 0 {
			if o.count > 0 && index > o.count {
				return nil
			}
			interval = o.plan.next(index - 1)
			if next, active := refinement.next(); active {
				interval, refinementStep = next, refinement.steps+1
			}
			if err := emit(event{Kind: "wait", At: localTime(time.Now()), Sample: index + 1, PlannedIdle: interval.String(), RefinementStep: refinementStep}); err != nil {
				return err
			}
			if err := waitInterval(ctx, &state, interval); err != nil {
				return err
			}
		}
		round := send()
		value, err := round.primary, round.primaryErr
		attempts, recovery, recoveryErr := round.attempts, round.recovery, round.recoveryErr
		if ctx.Err() != nil {
			return ctx.Err()
		}
		at := value.sentAt
		if at.IsZero() {
			at = time.Now()
		}
		e := event{Kind: "sample", At: localTime(at), Sample: index + 1, Attempts: attempts, RefinementStep: refinementStep}
		if index > 0 {
			e.PlannedIdle, e.Idle, e.SendGap = interval.String(), durationText(value.idle), durationText(value.gap)
		}
		if previous.IsValid() {
			e.Previous = previous.String()
		}
		if err != nil {
			failureErr := err
			if recoveryErr != nil {
				failureErr = recoveryErr
			}
			e.Status, e.Error = "error", failureErr.Error()
			if isTimeout(failureErr) {
				e.Status = "timeout"
			}
			// An unobserved request may have renewed/replaced the mapping. The
			// next success establishes a baseline instead of spanning the loss.
			previous = netip.AddrPort{}
			if recovery.mapped.IsValid() && recoveryErr == nil {
				e.Status, e.Previous, e.Error = "recovered", "", ""
				e.Mapped, e.RecoveryRTT = recovery.mapped.String(), durationText(recovery.rtt)
				previous = recovery.mapped
			}
		} else {
			e.Mapped, e.RTT = value.mapped.String(), durationText(value.rtt)
			e.Status = classify(previous, value.mapped)
			if index == 0 {
				e.Status = "baseline"
			}
			if previous.IsValid() {
				e.IPChanged = previous.Addr() != value.mapped.Addr()
				e.PortChanged = previous.Port() != value.mapped.Port()
			}
			previous = value.mapped
		}
		updated := refinement.observe(e.Status, previous, value.idle, refinementStep > 0)
		totals.add(e, value.idle)
		totals.ExpiryEstimate = refinement.estimate()
		if outputErr := emit(e); outputErr != nil {
			return outputErr
		}
		if updated {
			if outputErr := emit(event{Kind: "estimate", At: localTime(time.Now()), Estimate: totals.ExpiryEstimate}); outputErr != nil {
				return outputErr
			}
		}
		if err != nil && value.sentAt.IsZero() {
			return err
		}
		if recoveryErr != nil && recovery.sentAt.IsZero() {
			return recoveryErr
		}
		if index == 0 && err != nil && !previous.IsValid() {
			if recoveryErr != nil {
				err = recoveryErr
			}
			return fmt.Errorf("初始 STUN 采样失败：%w", err)
		}
	}
}

func printEvent(out io.Writer, e event) error {
	switch e.Kind {
	case "start":
		_, err := fmt.Fprintf(out, "固定本机 UDP 地址：%s\n固定 STUN 目标：%s → %s\n采样方式：每轮结束后关闭，下一轮重绑同一本机地址\n", e.LocalSocket, e.STUNServer, e.STUNEndpoint)
		return err
	case "wait":
		text := fmt.Sprintf("%s #%d 等待静默 %s", e.At, e.Sample, e.PlannedIdle)
		if e.RefinementStep > 0 {
			text += fmt.Sprintf("（区间细分 %d/%d）", e.RefinementStep, maxRefinementSteps)
		}
		_, err := fmt.Fprintln(out, text)
		return err
	case "estimate":
		_, err := fmt.Fprintln(out, estimateText(e.Estimate))
		return err
	case "sample":
		labels := map[string]string{
			"baseline": "初始映射", "baseline_reset": "重新建立比较基准", "same_mapping": "映射未变",
			"port_changed": "端口变化（疑似映射重建）", "ip_changed": "公网 IP 变化",
			"ip_and_port_changed": "公网 IP 和端口变化", "timeout": "超时（无法判断）", "error": "错误（无法判断）",
			"recovered": "重新建立比较基准",
		}
		mapped := e.Mapped
		if mapped == "" {
			mapped = "未知"
		}
		if e.Previous != "" {
			mapped = e.Previous + " → " + mapped
		}
		text := fmt.Sprintf("%s #%d %s；映射=%s", e.At, e.Sample, labels[e.Status], mapped)
		if e.Idle != "" {
			text += fmt.Sprintf("；空闲=%s（计划 %s）；发送间隔=%s", e.Idle, e.PlannedIdle, e.SendGap)
		}
		rtt := e.RTT
		if rtt == "" {
			rtt = e.RecoveryRTT
		}
		if rtt != "" {
			text += "；RTT=" + rtt
		}
		if e.Error != "" {
			text += "；" + e.Error
		}
		_, err := fmt.Fprintln(out, text)
		return err
	case "summary":
		s := e.Summary
		text := fmt.Sprintf("采样 %d 次：映射未变 %d，同 IP 端口变化 %d，公网 IP 变化 %d，超时 %d，错误 %d。", s.Samples, s.SameMapping, s.SameIPPortChanges, s.IPChanges, s.Timeouts, s.Errors)
		if s.MaxSameMappingIdle != "" {
			text += "\n映射未变的最长观测空闲：" + s.MaxSameMappingIdle
		}
		if s.MinPortChangeIdle != "" {
			text += "\n同 IP 端口变化的最短观测空闲：" + s.MinPortChangeIdle
		}
		if s.ExpiryEstimate != nil {
			text += "\n" + estimateText(s.ExpiryEstimate)
		}
		text += "\n观测值用于选择下一轮间隔，不是严格寿命上下界；映射过期后可能复用相同端口。"
		_, err := fmt.Fprintln(out, text)
		return err
	}
	return nil
}

func estimateText(e *expiryEstimate) string {
	if e.Status == "inconclusive" {
		return fmt.Sprintf("观测不一致或公网 IP 变化，无法估计映射失效区间（已细分 %d/%d 次）。", e.Steps, maxRefinementSteps)
	}
	status := "细分中"
	if e.Status == "complete" {
		status = "细分结束"
	}
	return fmt.Sprintf("疑似映射失效区间：%s ～ %s（%s，%d/%d 次）。", e.LowerIdle, e.UpperIdle, status, e.Steps, maxRefinementSteps)
}

func run(args []string, out, errOut io.Writer) int {
	o, err := parseOptions(args, out)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	setupCtx, setupCancel := context.WithTimeout(ctx, o.timeout)
	defer setupCancel()
	endpoint, err := resolveEndpoint(setupCtx, o.server)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return 0
		}
		fmt.Fprintln(errOut, "解析 STUN 目标失败：", err)
		return 1
	}
	setupCancel()
	encoder := json.NewEncoder(out)
	emit := func(e event) error {
		if o.json {
			return encoder.Encode(e)
		}
		return printEvent(out, e)
	}
	if err := session(ctx, endpoint, o, emit); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(errOut, err)
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
