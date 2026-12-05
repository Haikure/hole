package core

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"syscall"
)

// FaultHelp describes an error without changing its code or diagnostic message.
// Severity describes the notice, not whether the engine will retry; connection
// state remains authoritative for recovery and terminal failures.
type FaultHelp struct {
	Title    string `json:"title"`
	Hint     string `json:"hint"`
	Severity string `json:"severity"`
	Action   string `json:"action"`
}

// MarshalJSON adds presentation fields to every error boundary, including
// snapshots, events and bridge command errors. Older hosts can ignore them.
func (f Fault) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		FaultHelp
	}{f.Code, f.Message, ExplainFault(f.Code, "")})
}

// ExplainFault is shared by CLI and native hosts. Scope is signal, peer or
// service when known; it only refines advice for an unclassified network error.
func ExplainFault(code, scope string) FaultHelp {
	h := FaultHelp{Title: "连接出现问题", Hint: "请查看原始错误和运行日志，确认失败位置；反馈问题时附上错误代码。", Severity: "error", Action: "logs"}
	switch code {
	case "signal_auth_failed":
		h.Title, h.Hint, h.Action = "信令服务器认证失败", "请核对信令密码是否与服务器一致；房间密码是另一项配置。", "settings"
	case "signal_access_denied":
		h.Title, h.Hint, h.Action = "信令服务器拒绝访问", "请检查信令密码，以及服务器或反向代理的访问规则。", "settings"
	case "invalid_token":
		h.Title, h.Hint, h.Action = "房间密码不匹配", "请核对房间号和房间密码，与已加入该房间的设备保持一致。", "settings"
	case "peer_auth_failed", "auth_failed":
		h.Title, h.Hint, h.Action = "对端认证未通过", "请确认两端使用相同的房间和房间密码，并检查客户端版本；仅凭此错误无法确定是密码还是身份信息不一致。", "settings"
	case "peer_auth_timeout":
		h.Title, h.Hint, h.Action = "对端认证超时", "请确认对端在线、两端房间密码一致且客户端版本兼容，并检查信令连接是否稳定。", "settings"
	case "peer_identity_mismatch":
		h.Title, h.Hint, h.Action = "对端身份验证失败", "请确认连接的是预期设备，核对两端房间、房间密码及客户端版本。", "settings"
	case "address_in_use":
		h.Title, h.Hint, h.Action = "本机端口已被占用", "请更换发生错误的本机监听端口，或关闭占用该端口的程序。", "services"
	case "permission_denied":
		h.Title, h.Hint, h.Action = "操作被系统拒绝", "请检查应用的网络权限和监听地址；使用低端口时可改用 1024 以上的端口。", "settings"
	case "network_dns_failed":
		h.Title, h.Hint, h.Action = "无法解析服务器地址", "请核对服务器域名，检查 DNS 设置或切换网络后重试。", "network"
	case "network_timeout":
		h.Title, h.Hint, h.Severity, h.Action = "网络连接超时", "请检查网络、目标地址和防火墙；持续超时时可切换网络后重试。", "warning", "network"
	case "connection_refused":
		h.Title, h.Hint, h.Action = "目标拒绝连接", "请确认目标服务已启动、地址和端口正确，并检查防火墙规则。", "network"
	case "network_unreachable", "no_network":
		h.Title, h.Hint, h.Severity, h.Action = "当前网络不可达", "请恢复网络或切换可用网络，再查看连接状态。", "warning", "network"
	case "connection_closed":
		h.Title, h.Hint, h.Severity = "网络连接已断开", "请查看重连状态；反复断开时检查网络、服务器日志和代理超时设置。", "warning"
	case "tls_certificate_invalid":
		h.Title, h.Hint, h.Action = "服务器证书校验失败", "请核对服务器域名、设备时间和服务器证书链，修复后重试。", "settings"
	case "signal_endpoint_invalid":
		h.Title, h.Hint, h.Action = "信令地址无法建立 WebSocket 连接", "请核对服务器 URL 的路径，并确认反向代理允许 WebSocket 升级。", "settings"
	case "signal_rate_limited":
		h.Title, h.Hint, h.Severity = "信令请求受到限流", "请稍后查看自动重连状态，避免反复手动重连；持续出现时检查服务器限流设置。", "warning"
	case "signal_server_unavailable", "server_error":
		h.Title, h.Hint, h.Severity = "信令服务器暂时不可用", "请稍后查看自动重连状态；持续出现时检查 Worker 或反向代理的运行状态。", "warning"
	case "signal_handshake_failed":
		h.Title, h.Hint, h.Action = "信令握手未完成", "请根据 HTTP 状态检查服务器地址、访问规则和反向代理配置。", "settings"
	case "network_error":
		h.Title, h.Hint, h.Action = "设备或服务网络连接失败", "请检查对端是否在线、目标服务是否启动，以及防火墙是否允许连接。", "diagnostics"
		if scope == "signal" {
			h.Title, h.Hint, h.Action = "暂时无法连接信令服务器", "请检查本机网络、服务器地址和服务器可用性；具体原因见原始信息。", "settings"
		} else if scope == "" {
			h.Title, h.Hint = "网络连接失败", "请根据原始错误检查网络和目标地址；持续失败时查看运行日志。"
		}
	case "worker_upgrade_required", "peer_upgrade_required", "protocol_mismatch", "api_version_mismatch":
		h.Title, h.Hint = "连接协议不兼容", "请检查两端客户端与 Worker 的版本，按原始信息更新对应组件。"
	case "invalid_config", "invalid_request", "insecure_signal":
		h.Title, h.Hint, h.Action = "连接配置需要调整", "请按原始错误修正配置；信令使用 wss://，本地 ws:// 测试需要显式允许。", "settings"
	case "fixed_relay_conflict":
		h.Title, h.Hint, h.Action = "固定入口与仅中继要求冲突", "请调整固定入口或任一端的仅中继配置后重试。", "network"
	case "fixed_path_failed":
		h.Title, h.Hint, h.Severity, h.Action = "固定入口连接失败", "当前仅重试固定入口，不会切换到 ICE 或 TURN。请检查公布地址、UDP 端口和监听端。", "warning", "network"
	case "ice_path_failed":
		h.Title, h.Hint, h.Severity, h.Action = "当前路径未连通", "核心会按当前连接策略继续尝试；持续失败时检查双方网络和中继配置。", "warning", "network"
	case "turn_request_timeout", "relay_credentials_unavailable", "turn_rate_limited":
		h.Title, h.Hint, h.Severity, h.Action = "中继凭据尚未就绪", "请检查 TURN 配置和服务器可用性；核心会按当前策略继续尝试，请勿频繁手动重连。", "warning", "network"
	case "relay_unavailable", "hole_unavailable", "relay_capacity":
		h.Title, h.Hint, h.Severity, h.Action = "中继暂时不可用", "请检查中继设备是否在线、容量和配置是否可用；后续尝试遵循当前连接策略。", "warning", "network"
	case "service_refused":
		h.Title, h.Hint, h.Action = "目标服务拒绝连接", "请在提供端启动目标服务，并核对服务监听地址和端口。", "services"
	case "service_timeout":
		h.Title, h.Hint, h.Action = "目标服务连接超时", "请检查提供端服务的地址和端口，以及防火墙是否允许访问。", "services"
	case "service_unavailable":
		h.Title, h.Hint, h.Action = "目标服务未响应", "请检查提供端的服务是否运行、地址和端口是否正确，以及防火墙是否允许访问。", "services"
	case "session_open_timeout":
		h.Title, h.Hint, h.Action = "建立应用会话超时", "请检查对端和目标服务状态，连接恢复后重新发起应用请求。", "services"
	case "session_expired", "session_closed":
		h.Title, h.Hint, h.Action = "应用会话已结束", "原会话已无法续接，请在使用该服务的应用中重新连接。", "services"
	case "session_transport_interrupted":
		h.Title, h.Hint, h.Severity = "应用会话传输中断", "核心正在尝试续接，请查看连接恢复状态。", "warning"
	case "session_canceled", "operation_canceled":
		h.Title, h.Hint, h.Severity = "操作已取消", "如需继续，请重新发起操作。", "info"
	case "member_limit":
		h.Title, h.Hint = "房间设备数量已达上限", "请断开不再使用的设备，或使用其他房间。"
	case "transport_limit", "session_limit":
		h.Title, h.Hint, h.Action = "连接数量已达上限", "请关闭不再使用的服务或会话，再检查资源限额配置。", "services"
	case "duplicate_provide_id":
		h.Title, h.Hint, h.Action = "服务 ID 重复", "同一房间内有多台设备提供相同的服务 ID。请修改提供端 ID，并同步修改对应使用端的服务 ID。", "services"
	case "signal_backpressure", "config_update_timeout":
		h.Title, h.Hint, h.Severity = "信令同步暂未完成", "核心正在恢复连接或同步配置；持续出现时请检查网络与服务器负载。", "warning"
	case "stale_client_epoch", "stale_generation", "not_joined":
		h.Title, h.Hint, h.Severity = "连接状态正在同步", "请等待当前连接完成同步，再查看最新状态。", "info"
	case "transport_not_authorized", "mapping_not_authorized", "invalid_handshake", "invalid_session_state", "invalid_join":
		h.Title, h.Hint = "连接请求未通过校验", "请核对双方服务配置和客户端版本；持续出现时附上原始错误排查。"
	case "network_socket_bind_failed", "network_interfaces_failed", "network_interfaces_invalid", "ice_network_adapter_missing":
		h.Title, h.Hint, h.Action = "当前网络无法用于连接", "请重新选择可用网络；持续出现时重新打开应用并查看网络诊断。", "network"
	case "already_running":
		h.Title, h.Hint, h.Severity, h.Action = "连接已经启动", "请使用保存并应用配置，或停止后重新连接。", "info", "settings"
	case "engine_closed":
		h.Title, h.Hint = "连接引擎已关闭", "请重新打开应用或重新启动命令。"
	case "cli_only":
		h.Title, h.Hint, h.Action = "当前客户端不支持此配置", "中继服务需要使用 CLI 启动；请关闭本机中继服务配置后重试。", "settings"
	}
	return h
}

// Windows socket errors use Winsock values rather than the POSIX-compatible
// Errno constants. The Windows file installs these aliases before use.
var socketErrorAliases map[syscall.Errno]syscall.Errno

func isSocketError(err error, code syscall.Errno) bool {
	if errors.Is(err, code) {
		return true
	}
	alias, ok := socketErrorAliases[code]
	return ok && errors.Is(err, alias)
}

func classifyError(err error) *Fault {
	if err == nil {
		return nil
	}
	var fault *Fault
	if errors.As(err, &fault) && fault != nil {
		copy := *fault
		return &copy
	}
	var dns *net.DNSError
	var network net.Error
	var certificate *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalidCertificate x509.CertificateInvalidError
	code := "network_error"
	switch {
	case errors.Is(err, context.Canceled):
		code = "operation_canceled"
	case isSocketError(err, syscall.EADDRINUSE):
		code = "address_in_use"
	case errors.Is(err, os.ErrPermission), isSocketError(err, syscall.EACCES):
		code = "permission_denied"
	case errors.As(err, &dns):
		code = "network_dns_failed"
	case errors.As(err, &certificate), errors.As(err, &unknownAuthority), errors.As(err, &hostname), errors.As(err, &invalidCertificate):
		code = "tls_certificate_invalid"
	case isSocketError(err, syscall.ECONNREFUSED):
		code = "connection_refused"
	case isSocketError(err, syscall.ENETUNREACH), isSocketError(err, syscall.EHOSTUNREACH):
		code = "network_unreachable"
	case errors.Is(err, context.DeadlineExceeded), isSocketError(err, syscall.ETIMEDOUT), errors.As(err, &network) && network.Timeout():
		code = "network_timeout"
	case errors.Is(err, io.EOF), errors.Is(err, net.ErrClosed), isSocketError(err, syscall.ECONNRESET), isSocketError(err, syscall.ECONNABORTED), errors.Is(err, syscall.EPIPE):
		code = "connection_closed"
	}
	return &Fault{Code: code, Message: err.Error()}
}

func signalHandshakeFault(status int) *Fault {
	code := "signal_handshake_failed"
	switch {
	case status == http.StatusUnauthorized:
		code = "signal_auth_failed"
	case status == http.StatusForbidden:
		code = "signal_access_denied"
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed || status == http.StatusOK || status == http.StatusUpgradeRequired || status >= 300 && status < 400:
		code = "signal_endpoint_invalid"
	case status == http.StatusTooManyRequests:
		code = "signal_rate_limited"
	case status >= 500:
		code = "signal_server_unavailable"
	}
	// Do not copy response bodies, headers or URLs: they can contain credentials
	// or HTML from an upstream proxy and are not useful as a user-facing error.
	return &Fault{Code: code, Message: fmt.Sprintf("信令 WebSocket 握手失败：HTTP %d %s", status, http.StatusText(status))}
}
