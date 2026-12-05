package core

import (
	"bufio"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestClassifyErrorPreservesTypedCauses(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{syscall.EADDRINUSE, "address_in_use"},
		{syscall.EACCES, "permission_denied"},
		{&net.DNSError{Err: "no such host", Name: "signal.invalid", IsNotFound: true}, "network_dns_failed"},
		{&net.DNSError{Err: "timeout", IsTimeout: true}, "network_dns_failed"},
		{context.DeadlineExceeded, "network_timeout"},
		{context.Canceled, "operation_canceled"},
		{syscall.ECONNREFUSED, "connection_refused"},
		{syscall.ENETUNREACH, "network_unreachable"},
		{syscall.ETIMEDOUT, "network_timeout"},
		{syscall.ECONNABORTED, "connection_closed"},
		{io.EOF, "connection_closed"},
		{x509.UnknownAuthorityError{}, "tls_certificate_invalid"},
		{errors.New("unrecognized failure"), "network_error"},
	} {
		t.Run(tc.code+"/"+tc.err.Error(), func(t *testing.T) {
			err := fmt.Errorf("connect: %w", &net.OpError{Op: "dial", Net: "tcp", Err: tc.err})
			fault := classifyError(err)
			if fault.Code != tc.code || fault.Message != err.Error() {
				t.Fatalf("lost typed cause or diagnostic context: %+v", fault)
			}
		})
	}
	if classifyError(nil) != nil {
		t.Fatal("nil error became a failure")
	}
	original := &Fault{Code: "service_refused", Message: "target detail"}
	copy := classifyError(fmt.Errorf("wrapped: %w", original))
	copy.Message = "changed"
	if copy.Code != original.Code || original.Message != "target detail" {
		t.Fatal("typed fault was replaced or mutated")
	}
}

func TestSocketFaultAliases(t *testing.T) {
	// On non-Windows hosts inject one foreign errno to exercise the same
	// wrapping and matching used by the Windows adapter without real sockets.
	if len(socketErrorAliases) == 0 {
		previous := socketErrorAliases
		socketErrorAliases = map[syscall.Errno]syscall.Errno{syscall.ECONNREFUSED: syscall.Errno(10061)}
		defer func() { socketErrorAliases = previous }()
	}
	for code, alias := range socketErrorAliases {
		err := fmt.Errorf("platform socket: %w", &net.OpError{Op: "dial", Net: "tcp", Err: alias})
		if got, want := classifyError(err).Code, classifyError(code).Code; got != want {
			t.Fatalf("alias %d classified as %q, want %q", alias, got, want)
		}
		if code == syscall.ECONNREFUSED && serviceSessionFault(err, "127.0.0.1:22", false).Code != "service_refused" {
			t.Fatal("service connection lost the platform error cause")
		}
	}
}

func TestFaultJSONPreservesDiagnosticsAndAddsAdvice(t *testing.T) {
	for _, code := range []string{"peer_auth_failed", "fixed_path_failed", "relay_unavailable", "new_server_code"} {
		original := Fault{Code: code, Message: "raw detail\nwith context"}
		data, err := json.Marshal(Event{Kind: "transport", Error: &original})
		if err != nil {
			t.Fatal(err)
		}
		var decoded struct {
			Error struct {
				Code, Message, Title, Hint, Severity, Action string
			}
		}
		if err := json.Unmarshal(data, &decoded); err != nil {
			t.Fatal(err)
		}
		f := decoded.Error
		if f.Code != code || f.Message != original.Message || f.Title == "" || f.Hint == "" || f.Severity == "" || f.Action == "" {
			t.Fatalf("incomplete wire fault: %s", data)
		}
		var legacy Event
		if err := json.Unmarshal(data, &legacy); err != nil || *legacy.Error != original {
			t.Fatal("old code/message reader is no longer compatible", err)
		}
		if code == "fixed_path_failed" && (!strings.Contains(f.Hint, "仅重试固定入口") || f.Severity != "warning") {
			t.Fatal("fixed path recovery advice changed", f)
		}
		if code == "relay_unavailable" && strings.Contains(f.Hint, "优先尝试直连") {
			t.Fatal("relay-only configuration received direct-path advice")
		}
	}
}

// Exercise the real WebSocket dial failure boundary without external services
// or listening ports. The HTTP body deliberately contains a fake secret.
type handshakeFailurePlatform struct {
	DefaultPlatform
	status int
}

func (p handshakeFailurePlatform) DialSignal(ctx context.Context, network, address string) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		_ = server.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := http.ReadRequest(bufio.NewReader(server)); err == nil {
			response := http.Response{StatusCode: p.status, ProtoMajor: 1, ProtoMinor: 1,
				Header: http.Header{"X-Private": {"FAKE_SECRET"}}, Body: io.NopCloser(strings.NewReader("FAKE_SECRET")), ContentLength: 11}
			_ = response.Write(server)
		}
	}()
	return client, nil
}

func TestSignalHandshakeReportsHTTPStatus(t *testing.T) {
	for _, tc := range []struct {
		status int
		code   string
	}{
		{401, "signal_auth_failed"}, {403, "signal_access_denied"}, {404, "signal_endpoint_invalid"},
		{200, "signal_endpoint_invalid"}, {302, "signal_endpoint_invalid"}, {429, "signal_rate_limited"},
		{503, "signal_server_unavailable"}, {400, "signal_handshake_failed"},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			c := roomTestCoordinator(t, "client")
			c.platform = handshakeFailurePlatform{status: tc.status}
			r := c.request()
			r.ServerURL = "ws://127.0.0.1/ws?secret=FAKE_SECRET"
			err, changed := c.connect(r, &r, 0)
			var fault *Fault
			if changed || !errors.As(err, &fault) || fault.Code != tc.code || !strings.Contains(fault.Message, fmt.Sprint(tc.status)) {
				t.Fatalf("wrong handshake failure: %v", err)
			}
			if strings.Contains(fault.Message, "FAKE_SECRET") {
				t.Fatal("HTTP error exposed response body, headers or URL")
			}
		})
	}
}
