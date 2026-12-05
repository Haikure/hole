package main

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"hole/core"
)

const (
	logLevelInfo  = "INFO  "
	logLevelWarn  = "WARN  "
	logLevelError = "ERROR "
	logLevelDebug = "DEBUG "
)

func logServer(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "[invalid-server]"
	}
	return u.Scheme + "://" + u.Host + u.EscapedPath()
}

// Escape terminal control characters while preserving readable Chinese.
func logText(value string) string {
	quoted := strconv.Quote(value)
	return quoted[1 : len(quoted)-1]
}

func logIdent(value string) string {
	if value == "" || strings.ContainsAny(value, " \t\r\n:()") {
		return strconv.Quote(value)
	}
	return logText(value)
}

func logValue(value string) string {
	if strings.ContainsAny(value, " \t\r\n=()") {
		return strconv.Quote(value)
	}
	return logText(value)
}

func logDuration(milliseconds int64) string {
	if milliseconds < 1000 {
		return fmt.Sprintf("%dms", milliseconds)
	}
	return fmt.Sprintf("%.1fs", float64(milliseconds)/1000)
}

func logPhase(phase string) string {
	switch phase {
	case "peer_relay":
		return "节点中继"
	case "hole":
		return "Hole 中继"
	case "fixed":
		return "固定入口直连"
	case "direct":
		return "直连"
	case "relay_udp":
		return "UDP 中继"
	case "relay_tcp", "relay_tcp_80":
		return "TCP 中继"
	case "relay_tls", "relay_tls_443":
		return "TLS 中继"
	default:
		return ""
	}
}

func logPath(p core.PeerTransportSnapshot) string {
	switch p.PathType {
	case "peer_relay":
		return "节点中继 · " + logText(p.RelayDevice)
	case "hole":
		return "Hole 中继 · " + logText(p.RelayDevice)
	case "fixed":
		return "固定入口直连"
	case "direct":
		return "直连"
	case "relay":
		if p.RelaySide == "remote" {
			if p.RemoteRelayProtocol != "" {
				return strings.ToUpper(logText(p.RemoteRelayProtocol)) + " 对端中继"
			}
			return "对端中继"
		}
		if p.RelaySide == "both" && p.RelayProtocol != "" && p.RemoteRelayProtocol != "" && p.RelayProtocol != p.RemoteRelayProtocol {
			return strings.ToUpper(logText(p.RelayProtocol)) + "/" + strings.ToUpper(logText(p.RemoteRelayProtocol)) + " 中继"
		}
		if p.RelayProtocol != "" {
			return strings.ToUpper(logText(p.RelayProtocol)) + " 中继"
		}
		return "中继"
	default:
		return ""
	}
}

func logRoute(p core.PeerTransportSnapshot) string {
	path := logPath(p)
	if path == "" {
		return ""
	}
	if p.AddressFamily != "" {
		return path + "/" + logText(p.AddressFamily)
	}
	return path
}

func logPeerEndpoint(p core.PeerTransportSnapshot) string {
	if p.PathType == "peer_relay" {
		// The inner QUIC addresses are virtual. The snapshot renderer supplies
		// the current address of the existing direct connection to the relay.
		if p.RelayAccessAddress != "" {
			return "中继 " + logValue(p.RelayAccessAddress)
		}
		return ""
	}
	if p.PathType == "hole" && p.RelayAccessAddress != "" {
		return "中继 " + logValue(p.RelayAccessAddress)
	}
	if p.RemoteAddress != "" {
		label := "对端 "
		if p.PathType == "hole" {
			label = "中继 "
		} else if p.RemoteType == "relay" || p.RelaySide == "remote" || p.RelaySide == "both" {
			label = "对端中继 "
		}
		return label + logValue(p.RemoteAddress)
	}
	return ""
}

func logCause(f *core.Fault) string {
	if f == nil {
		return ""
	}
	return core.ExplainFault(f.Code, "").Title
}

func logDetail(f *core.Fault) string {
	if f == nil {
		return "原因未知"
	}
	message := logText(f.Message)
	if message == "" || message == logText(f.Code) {
		return logText(f.Code)
	}
	return logText(f.Code) + ": " + message
}

func logFault(f *core.Fault) string {
	detail := logDetail(f)
	if f == nil {
		return detail
	}
	return detail + "; " + logText(core.ExplainFault(f.Code, "").Hint)
}

func logAppendField(line, name, value string) string {
	if value == "" {
		return line
	}
	return line + " " + name + "=" + logValue(value)
}

func (r *cliReporter) debugEvent(e core.Event) {
	if !r.debug || (e.Error == nil && e.Kind != "log" && e.Kind != "session") {
		return
	}
	defer r.logScope(logEventContext(e))()
	key := "debug/" + e.Kind + "/" + e.Peer + "/" + e.MappingID + "/" + e.Stage
	if e.Kind == "log" && e.State == "" && e.Stage == "" && e.Peer == "" && e.Phase == "" && e.TransportGeneration == 0 && e.Error == nil {
		r.problem(key, logLevelDebug, "core "+logText(e.Message))
		return
	}
	kind := e.Kind
	if kind == "log" {
		kind = "core"
	}
	line := logText(kind) + " " + logValue(e.State)
	line = logAppendField(line, "mapping", e.MappingID)
	line = logAppendField(line, "proto", e.Protocol)
	line = logAppendField(line, "peer", e.Peer)
	line = logAppendField(line, "target", e.Target)
	line = logAppendField(line, "session", e.SessionID)
	line = logAppendField(line, "stage", e.Stage)
	line = logAppendField(line, "path", e.Path)
	line = logAppendField(line, "phase", e.Phase)
	if e.TransportGeneration > 0 {
		line += fmt.Sprintf(" gen=%d", e.TransportGeneration)
	}
	if e.Resume {
		line += " resume=true"
	}
	if e.Error != nil {
		line += " err=" + logValue(e.Error.Code) + " msg=" + strconv.Quote(logText(e.Error.Message))
	}
	line = logAppendField(line, "message", e.Message)
	r.problem(key, logLevelDebug, line)
}

func (r *cliReporter) debugPeer(p core.PeerTransportSnapshot) {
	if !r.debug {
		return
	}
	line := logText(p.PeerID) + " state=" + logValue(p.State) + " phase=" + logValue(p.Phase)
	line += fmt.Sprintf(" gen=%d channels=%d/%d", p.Generation, p.ActiveChannels, p.MappingCount)
	line = logAppendField(line, "pending", p.PendingPhase)
	if p.PathType != "" {
		line += " path=" + logValue(logRoute(p))
		if p.RelaySide != "" {
			line += " relay_side=" + logValue(p.RelaySide)
			if p.RelaySide == "remote" && p.RemoteRelayProtocol == "" {
				line += " remote_relay_proto=unreported"
			} else if p.RelaySide == "remote" {
				line += " remote_relay_proto=" + logValue(p.RemoteRelayProtocol)
			} else if p.RelayProtocol != "" {
				line += " relay_proto=" + logValue(p.RelayProtocol)
			}
		}
		if p.AddressFamily != "" {
			line += " family=" + logValue(p.AddressFamily)
		}
		if p.LocalAddress != "" {
			line += " local=" + logValue(p.LocalAddress)
		}
		if p.RemoteAddress != "" {
			line += " remote=" + logValue(p.RemoteAddress)
		}
		if p.ConnectMS > 0 {
			line += " connect=" + logDuration(p.ConnectMS)
		}
	}
	if p.DatagramLimit > 0 {
		line += fmt.Sprintf(" datagram_limit=%d", p.DatagramLimit)
	}
	if p.RetryCount > 0 {
		line += fmt.Sprintf(" retries=%d", p.RetryCount)
	}
	if p.Error != nil {
		line += " err=" + logValue(p.Error.Code) + " msg=" + strconv.Quote(logText(p.Error.Message))
	}
	r.debugf("%s", line)
	for _, pair := range p.CandidatePairs {
		line := "pair " + logValue(pair.LocalType) + " " + logValue(pair.LocalAddress) + " -> " + logValue(pair.RemoteType) + " " + logValue(pair.RemoteAddress)
		line += " " + logValue(pair.State) + fmt.Sprintf(" legs=%d", pair.RelayLegs)
		if pair.RTTMS > 0 {
			line += " rtt=" + logDuration(pair.RTTMS)
		}
		if pair.Selected {
			line += " selected"
		}
		line += " peer=" + logValue(p.PeerID) + " phase=" + logValue(p.Phase) + fmt.Sprintf(" gen=%d", p.Generation)
		r.debugf("%s", line)
	}
}
