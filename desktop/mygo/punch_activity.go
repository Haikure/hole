package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

// Only the latest attempt and round drive the live diagram. Older events remain
// available in the log and export, but must not animate a new connection attempt.
type punchActivity struct {
	run   core.NATPunchProcessRun
	event core.NATPunchProcessEvent
	round core.NATPunchProcessRound
}

func latestPunchActivity(process core.NATPunchProcess) punchActivity {
	var activity punchActivity
	if len(process.Attempts) == 0 {
		return activity
	}
	activity.run = process.Attempts[len(process.Attempts)-1]
	if rounds := activity.run.Rounds; len(rounds) > 0 {
		activity.round = rounds[len(rounds)-1]
	}
	for i := len(process.Events) - 1; i >= 0; i-- {
		e := process.Events[i]
		if e.Generation != activity.run.Generation || activity.round.Round > 0 && e.Round != activity.round.Round {
			continue
		}
		if punchDatagram(e) || e.Kind == "socket_selected" || e.Kind == "ice_selected" {
			activity.event = e
			break
		}
	}
	return activity
}

func punchDatagram(e core.NATPunchProcessEvent) bool {
	switch e.Kind {
	case "stun_packet", "stun_error", "probe_sent", "probe_received", "ack_sent", "ack_received", "packet_rejected", "source_rejected":
		return true
	}
	return false
}

type punchMotion struct {
	transport  string
	generation uint64
	sequence   uint64
	started    time.Time
}

func (m *punchMotion) observe(transport string, activity punchActivity, now time.Time, reduced bool) {
	e := activity.event
	changed := m.transport != transport || m.generation != activity.run.Generation || m.sequence != e.Sequence
	if changed {
		m.transport, m.generation, m.sequence = transport, activity.run.Generation, e.Sequence
		m.started = now
	}
	if reduced || activity.run.State != "running" || !punchDatagram(e) || e.Kind == "stun_error" || e.Direction != "in" && e.Direction != "out" {
		m.started = time.Time{}
	}
}

func (m punchMotion) progress(now time.Time) (float32, bool) {
	if m.started.IsZero() {
		return 1, false
	}
	fraction := float32(now.Sub(m.started)) / float32(550*time.Millisecond)
	return min(1, max(0, fraction)), fraction < 1
}

// A context timer only runs while this page is visible. Packet motion uses
// repaint-only frames; decoding the trace is limited to four times a second.
func (a *desktopApp) pollPunch(c *ui.Context) {
	if a.engine == nil || a.punchID == "" {
		return
	}
	if !c.Now().Before(a.punchRefreshAt) {
		a.updatePunchOnMain()
		interval := 1500 * time.Millisecond
		if latestPunchActivity(a.punch).run.State == "running" {
			interval = 250 * time.Millisecond
		}
		a.punchRefreshAt = c.Now().Add(interval)
	}
	c.After(a.punchRefreshAt.Sub(c.Now()))
}

func (a *desktopApp) punchActivityCard(c *ui.Context) {
	activity := latestPunchActivity(a.punch)
	run, e := activity.run, activity.event
	a.punchMotion.observe(a.punch.TransportID, activity, c.Now(), a.reduceMotion)
	state, tone := "等待记录", muted(a.appearance())
	switch run.State {
	case "running":
		state, tone = "进行中", accent(a.appearance())
	case "connected", "complete":
		state, tone = "已完成", successColor(a.appearance())
	case "failed":
		state, tone = "本次尝试失败", dangerColor(a.appearance())
	case "cancelled":
		state = "已取消"
	case "insufficient":
		state, tone = "信息不足", warningColor(a.appearance())
	}
	stage := punchStage(run.Stage)
	if run.State == "connected" {
		stage, state = "业务通道就绪", "已连接"
	}
	localTitle, remoteTitle := "本机 UDP", "打洞目标"
	localSource := punchSource(valueOr(e.LocalAddressSource, e.AddressSource))
	remoteSource := "实际收发"
	if e.Kind == "ice_selected" {
		localTitle, remoteTitle = "本机候选", "对端候选"
		localSource, remoteSource = "ICE 候选", "选中线路"
	} else if e.Kind == "socket_selected" {
		remoteSource = "选中线路"
	} else if e.Direction == "in" {
		remoteTitle = "实际回包来源"
	} else if e.Kind == "stun_packet" || e.Kind == "stun_error" {
		remoteTitle = "STUN 服务"
	}
	local, remote := valueOr(e.LocalAddress, e.BoundAddress), e.RemoteAddress
	if remote == "" {
		remoteSource = "等待观测"
		if len(activity.round.Targets) > 0 {
			remote, remoteSource = activity.round.Targets[0], "算法预测 · 尚未观测收发"
		}
	}
	ui.Column(c).Label("打洞活动").FillWidth().Padding(22).Gap(14).Radius(16).Background(sheet(a.appearance())).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			statusIndicator(c, tone, run.State == "running", a.reduceMotion)
			label(c, state, 12, tone)
			label(c, punchPhase(run.Phase), 12, muted(a.appearance()))
			ui.Spacer(c)
			if run.Generation != 0 {
				label(c, fmt.Sprintf("第 %d 次尝试", run.Generation), 12, muted(a.appearance()))
			}
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(16).Children(func() {
			ui.Text(c, stage).Grow(1).FontSize(24).FontWeight(650).TextColor(ink(a.appearance()))
			label(c, fmt.Sprintf("%.3f s", float64(run.ElapsedMS)/1000), 16, tone)
		})
		ui.Row(c).FillWidth().Gap(28).Children(func() {
			punchEndpoint(c, localTitle, local, localSource, a.appearance())
			punchEndpoint(c, remoteTitle, remote, remoteSource, a.appearance())
		})
		a.punchPacketFlow(c, activity, tone)
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			title := valueOr(e.Title, "等待实际收发")
			if e.Direction == "out" {
				title = "发出 →  " + title
			} else if e.Direction == "in" {
				title = "收到 ←  " + title
			}
			ui.Text(c, title).Grow(1).FontSize(13).TextColor(ink(a.appearance()))
			if e.Sequence != 0 {
				label(c, fmt.Sprintf("最近活动 +%d ms", e.ElapsedMS), 12, muted(a.appearance()))
			}
		})
		if e.SocketID != "" || activity.round.Round > 0 {
			label(c, fmt.Sprintf("轮次 %d · 试探 %d · %s", activity.round.Round, e.Trial, valueOr(e.SocketID, "等待端口")), 12, muted(a.appearance()))
		}
	})
}

func punchEndpoint(c *ui.Context, title, address, source string, look appearance) {
	ui.Column(c).Grow(1).Basis(0).MinWidth(0).Gap(5).Children(func() {
		label(c, title, 12, muted(look))
		ui.Text(c, valueOr(address, "等待地址")).FillWidth().FontSize(16).FontWeight(600).TextColor(ink(look))
		label(c, source, 12, muted(look))
	})
}

func (a *desktopApp) punchPacketFlow(c *ui.Context, activity punchActivity, tone ui.Color) {
	e, motion := activity.event, a.punchMotion
	if e.Kind == "stun_error" || e.Kind == "packet_rejected" || e.Kind == "source_rejected" {
		tone = dangerColor(a.appearance())
	}
	ui.Box(c).Label("打洞报文方向").FillWidth().Height(42).Draw(func(p *ui.Painter, r ui.Rect) {
		left, right := ui.Point{X: r.X + 16, Y: r.Y + 21}, ui.Point{X: r.X + r.W - 16, Y: r.Y + 21}
		var line ui.Path
		line.MoveTo(left.X+16, left.Y).LineTo(right.X-16, right.Y)
		p.StrokePath(&line, 2, tone.Alpha(.2))
		for _, point := range []ui.Point{left, right} {
			diagramDisc(p, point, 16, tone.Alpha(.1))
		}
		p.Icon(iconMonitor, ui.Rect{X: left.X - 8, Y: left.Y - 8, W: 16, H: 16}, tone)
		p.Icon(iconNetwork, ui.Rect{X: right.X - 8, Y: right.Y - 8, W: 16, H: 16}, tone)
		if !punchDatagram(e) || e.Kind == "stun_error" || e.Direction != "in" && e.Direction != "out" {
			return
		}
		fraction, moving := motion.progress(p.Now())
		start, end := left.X+22, right.X-22
		if e.Direction == "in" {
			start, end = end, start
		}
		point := ui.Point{X: start + (end-start)*fraction, Y: left.Y}
		diagramDisc(p, point, 8, tone.Alpha(.12))
		diagramDisc(p, point, 3.5, tone)
		if moving {
			for i := 1; i <= 3; i++ {
				trail := fraction - float32(i)*.025
				if trail >= 0 {
					diagramDisc(p, ui.Point{X: start + (end-start)*trail, Y: left.Y}, 3-float32(i)*.5, tone.Alpha(.5-float32(i)*.1))
				}
			}
			p.AnimationFrameRate(30)
		}
	})
}

func punchPhase(phase string) string {
	return valueOr(map[string]string{"direct": "ICE 直连", "ice": "ICE", "pair": "配对缓存重连", "punch": "预测打洞", "hole": "Hole 中继", "relay": "UDP 中继", "relay_udp": "UDP 中继", "relay_tcp": "TCP 中继", "relay_tls": "TLS 中继", "nat": "NAT 采样"}[phase], phase)
}

func punchStage(stage string) string {
	return valueOr(map[string]string{
		"preparing": "准备连接", "waiting_nat": "等待 NAT 采样", "nat_sampling": "映射与过滤采样", "strategy": "选定打洞策略",
		"cache_hit": "复用有效 NAT 模型", "cache_miss": "没有匹配的 NAT 模型",
		"pair_cache": "恢复配对缓存", "pair_ready": "等待对端就绪",
		"reservation": "预约打洞时段", "model": "交换分配模型", "model_refresh": "交换分配模型", "dns": "解析 STUN", "binding": "绑定业务端口",
		"calibration_wait": "等待同步校准", "calibration": "校准公网映射", "coordination": "校验双方计划", "udp": "UDP 端口探测",
		"quic": "QUIC 握手", "mux": "身份与通道协商", "connected": "业务通道就绪", "ice": "ICE 候选检查",
		"nat_base": "同端口映射采样", "nat_extra": "新端口分配验证", "nat_classify": "汇总 NAT 分类证据",
		"nat_filter_base": "建立过滤探测基准", "nat_filter_ip_port": "变更响应 IP 与端口", "nat_filter_port": "变更响应端口",
		"nat_filter_alternate": "确认备用 IP 连通性", "nat_validate": "跨端口验证步长", "nat_reuse": "确认同目标映射稳定",
	}[stage], valueOr(stage, "等待打洞记录"))
}

func punchSource(source string) string {
	return valueOr(map[string]string{"socket": "绑定地址", "selected_network": "所选网络 IP", "selected_route": "实际选中路由", "stun": "STUN 返回", "peer_observed": "对端实际观测", "peer_reported": "对端上报", "ice_candidate": "ICE 候选"}[source], "等待观测")
}
