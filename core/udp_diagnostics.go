package core

import (
	"context"
	"errors"
	"net"
	"time"
)

// Both endpoints must advertise udp_diagnostics before sending control data;
// older endpoints treat any control byte as a request to retire the link.
type udpSessionNotice struct {
	Version   int    `json:"version"`
	SessionID string `json:"session_id"`
	State     string `json:"state"`
	Stage     string `json:"stage,omitempty"`
	Target    string `json:"target,omitempty"`
	Error     *Fault `json:"error,omitempty"`
}

func (c *clientTunnel) udpSessionEvent(id, target, state, stage string, fault *Fault, links ...*udpLink) {
	if c.emit == nil {
		return
	}
	// Control notices and service replies run concurrently. Publish recovery in
	// the same order as the protected fault state, without holding c.mu in emit.
	c.udpDiagnosticMu.Lock()
	defer c.udpDiagnosticMu.Unlock()
	c.mu.Lock()
	if len(links) > 0 && (c.udpLink != links[0] || links[0].ctx.Err() != nil) {
		c.mu.Unlock()
		return
	}
	if state == "active" && !c.udpFault {
		c.mu.Unlock()
		return
	}
	c.udpFault = fault != nil
	c.mu.Unlock()
	c.emit(Event{Kind: "session", MappingID: c.t.id, Protocol: "udp", Peer: c.t.peer,
		SessionID: id, Target: target, State: state, Stage: stage, Error: fault})
}

func (g *providerUDPGroup) emitNotice(notice udpSessionNotice, link *udpLink) {
	if g.emit != nil {
		g.emit(Event{Kind: "session", MappingID: g.key.mapping, Protocol: "udp", Peer: g.peer,
			SessionID: notice.SessionID, Target: notice.Target, State: notice.State, Stage: notice.Stage, Error: notice.Error})
	}
	if link != nil {
		link.notify(notice)
	}
}

func (g *providerUDPGroup) reportError(link *udpLink, id sessionID, stage string, err error) {
	g.diagnosticMu.Lock()
	defer g.diagnosticMu.Unlock()
	if g.ctx.Err() != nil || errors.Is(err, net.ErrClosed) || errors.Is(err, context.Canceled) {
		return
	}
	operation := map[string]string{"dial": "创建 UDP 服务会话失败", "write": "写入提供端 UDP 服务失败",
		"read": "读取提供端 UDP 服务回包失败", "open": "建立 UDP 服务会话失败"}[stage]
	notice := udpSessionNotice{Version: sessionProtocol, SessionID: id.String(), Target: g.target,
		State: "error", Stage: stage, Error: serviceOperationFault(err, g.target, operation)}
	now := time.Now()
	g.mu.Lock()
	if g.closed || link != nil && (g.link != link || link.ctx.Err() != nil) {
		g.mu.Unlock()
		return
	}
	if previous := g.lastFault; previous != nil && previous.Stage == stage && *previous.Error == *notice.Error && now.Sub(g.lastFaultAt) < time.Second {
		g.mu.Unlock()
		return
	}
	g.lastFault, g.lastFaultAt = &notice, now
	current := g.link
	g.mu.Unlock()
	g.logf("映射 %s UDP session_id=%s %s：%s", g.key.mapping, id, stage, notice.Error.Message)
	g.emitNotice(notice, current)
}

func (g *providerUDPGroup) recovered(id sessionID) {
	g.diagnosticMu.Lock()
	defer g.diagnosticMu.Unlock()
	g.mu.Lock()
	if g.closed || g.lastFault == nil {
		g.mu.Unlock()
		return
	}
	g.lastFault = nil
	link := g.link
	g.mu.Unlock()
	g.emitNotice(udpSessionNotice{Version: sessionProtocol, SessionID: id.String(), Target: g.target, State: "active"}, link)
}
