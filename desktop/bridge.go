package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"

	"hole/core"
)

const (
	responseCapacity = 4
	eventCapacity    = 64
	writeTimeout     = 5 * time.Second
)

var (
	errRequestTooLarge = errors.New("desktop bridge: request exceeds 1 MiB")
	errInput           = errors.New("desktop bridge: input read failed")
	errOutput          = errors.New("desktop bridge: output write failed")
	errOutputTimeout   = errors.New("desktop bridge: output stalled for too long")
)

type engine interface {
	Start(core.Request) error
	ApplyConfig(core.Request) error
	Stop() error
	Close() error
	NetworkChanged() error
	RenominateTransports() error
	RequestServiceDiscovery()
	Snapshot() core.Snapshot
	Events() <-chan core.Event
}

// Serve owns both streams and one Engine for the duration of the connection.
// Construction, hello/validate, and snapshots without discovery are passive.
// EOF, context cancellation, output failure, or shutdown closes the Engine.
// The streams must unblock pending Read/Write calls when Close is called;
// use the child process's dedicated stdin/stdout pipes, not shared streams.
func Serve(ctx context.Context, input io.ReadCloser, output io.WriteCloser) error {
	return ServeWithPlatform(ctx, input, output, core.DevicePlatformDesktop)
}

// ServeWithPlatform lets an embedded host identify its application while using
// the same stdio protocol and shared engine as the desktop host.
func ServeWithPlatform(ctx context.Context, input io.ReadCloser, output io.WriteCloser, platform core.DevicePlatform) error {
	if !platform.Valid() {
		return &core.Fault{Code: "invalid_platform", Message: "平台标识无效"}
	}
	return serve(ctx, input, output, core.NewEngine(core.Options{RetryNetwork: true, DevicePlatform: platform}), writeTimeout)
}

// ValidBackgroundID checks the instance name before selecting a transport.
func ValidBackgroundID(id string) bool {
	if len(id) != 16 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

type frame struct {
	data []byte
	err  error
}

type host struct {
	engine engine
	// A detached host owns its engine across successive client connections.
	// Only an explicit shutdown retires the listener and engine together.
	listener      io.Closer
	eventsDropped uint64
	audioID       uint64
	audioNext     uint64
	audioSequence uint64
	audioCaptured bool
}

func serve(parent context.Context, input io.ReadCloser, output io.WriteCloser, backend engine, timeout time.Duration) error {
	return (&host{engine: backend}).serve(parent, input, output, timeout)
}

func (h *host) serve(parent context.Context, input io.ReadCloser, output io.WriteCloser, timeout time.Duration) error {
	ctx, cancel := context.WithCancelCause(parent)
	frames := make(chan frame, 1)
	responses := make(chan []byte, responseCapacity)
	events := make(chan []byte, eventCapacity)
	audio := make(chan []byte, 4)
	readDone, writeDone, cleanupDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	context.AfterFunc(ctx, func() {
		defer close(cleanupDone)
		_ = input.Close()
		_ = output.Close()
		if h.listener == nil {
			_ = h.engine.Close()
		}
	})
	go func() {
		defer close(readDone)
		readFrames(ctx, input, frames)
	}()
	go func() {
		defer close(writeDone)
		writeFrames(ctx, cancel, output, responses, events, timeout, audio)
	}()
	defer func() {
		cancel(context.Canceled)
		<-cleanupDone
		<-readDone
		<-writeDone
	}()

	err := h.run(ctx, frames, responses, events, audio)
	// Graceful EOF/shutdown drains responses (including the shutdown ack), but
	// not a potentially stale event backlog. Each write still has a deadline.
	if h.listener == nil {
		_ = h.engine.Close()
	}
	close(responses)
	<-writeDone
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func readFrames(ctx context.Context, input io.Reader, frames chan<- frame) {
	send := func(f frame) bool {
		select {
		case frames <- f:
			return true
		case <-ctx.Done():
			return false
		}
	}
	s := bufio.NewScanner(input)
	s.Split(splitFrames)
	s.Buffer(make([]byte, 4096), MaxRequestBytes+2) // LF or CRLF is not payload.
	for s.Scan() {
		if len(s.Bytes()) > MaxRequestBytes {
			send(frame{err: errRequestTooLarge})
			return
		}
		if len(bytes.TrimSpace(s.Bytes())) == 0 {
			continue
		}
		if !send(frame{data: bytes.Clone(s.Bytes())}) {
			return
		}
	}
	err := s.Err()
	switch {
	case errors.Is(err, bufio.ErrTooLong):
		err = errRequestTooLarge
	case err != nil:
		err = errInput
	default:
		err = io.EOF
	}
	send(frame{err: err})
}

func splitFrames(data []byte, atEOF bool) (int, []byte, error) {
	if len(data) > 0 && data[0] == 0 {
		if len(data) >= voicePacketBytes {
			return voicePacketBytes, data[:voicePacketBytes], nil
		}
		if atEOF {
			return 0, nil, io.ErrUnexpectedEOF
		}
		return 0, nil, nil
	}
	return bufio.ScanLines(data, atEOF)
}

func writeFrames(ctx context.Context, cancel context.CancelCauseFunc, output io.Writer, responses, events <-chan []byte, timeout time.Duration, audio <-chan []byte) {
	write := func(data []byte) bool {
		timer := time.AfterFunc(timeout, func() { cancel(errOutputTimeout) })
		defer timer.Stop()
		for len(data) > 0 {
			n, err := output.Write(data)
			if err != nil || n <= 0 || n > len(data) {
				cancel(errOutput)
				return false
			}
			data = data[n:]
		}
		return ctx.Err() == nil
	}
	for {
		if ctx.Err() != nil {
			return
		}
		// Control replies are never dropped and take priority over notifications.
		select {
		case data, ok := <-responses:
			if !ok || !write(data) {
				return
			}
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return
		case data, ok := <-responses:
			if !ok || !write(data) {
				return
			}
		case data := <-events:
			if !write(data) {
				return
			}
		case data := <-audio:
			if !write(data) {
				return
			}
		}
	}
}

func (h *host) run(ctx context.Context, frames <-chan frame, responses, events chan<- []byte, audio chan []byte) error {
	coreEvents := h.engine.Events()
	ticker := time.NewTicker(20 * time.Millisecond)
	ticker.Stop()
	var audioTick <-chan time.Time
	defer ticker.Stop()
	reply := func(r response) bool {
		data, err := encodeMessage(r)
		if err != nil {
			data, _ = encodeMessage(response{JSONRPC: "2.0", ID: r.ID, Error: rpcFault(internalError, "response_too_large", "响应超过大小限制")})
		}
		select {
		case responses <- data:
			return true
		case <-ctx.Done():
			return false
		}
	}
	handle := func(f frame) (bool, error) {
		if f.err != nil {
			if errors.Is(f.err, io.EOF) {
				return true, nil
			}
			if errors.Is(f.err, errRequestTooLarge) {
				reply(response{JSONRPC: "2.0", Error: rpcFault(invalidRequest, "request_too_large", "请求超过 1 MiB，连接结束")})
			}
			return true, f.err
		}
		if len(f.data) > 0 && f.data[0] == 0 {
			h.capture(f.data)
			return false, nil
		}
		r, fault := decodeRequest(f.data)
		var result any
		shutdown := false
		if fault == nil {
			result, fault, shutdown = h.dispatch(r)
		}
		if h.audioID != 0 && audioTick == nil {
			ticker.Reset(20 * time.Millisecond)
			audioTick = ticker.C
		} else if h.audioID == 0 && audioTick != nil {
			ticker.Stop()
			audioTick = nil
		}
		if !reply(response{JSONRPC: "2.0", ID: r.ID, Result: result, Error: fault}) {
			return true, context.Cause(ctx)
		}
		return shutdown, nil
	}
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		// A busy event stream should not starve lifecycle requests.
		select {
		case f := <-frames:
			if stop, err := handle(f); stop {
				return err
			}
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-audioTick:
			if packet := h.playback(); packet != nil {
				select {
				case audio <- packet:
				default:
					select {
					case <-audio:
					default:
					}
					select {
					case audio <- packet:
					default:
					}
				}
			}
		case f := <-frames:
			if stop, err := handle(f); stop {
				return err
			}
		case event, ok := <-coreEvents:
			if !ok {
				coreEvents = nil
				continue
			}
			// Match the Android facade: diagnostics use structured state, not
			// raw Go logs. Intentionally filtered logs are not queue loss.
			if event.Kind == "log" {
				continue
			}
			data, err := encodeMessage(notification{JSONRPC: "2.0", Method: "event", Params: event})
			if err != nil {
				h.eventsDropped++
				continue
			}
			select {
			case events <- data:
			default:
				h.eventsDropped++
			}
		}
	}
}

func (h *host) dispatch(r request) (any, *rpcError, bool) {
	accepted := struct {
		Accepted bool `json:"accepted"`
	}{true}
	if r.Method == "nat_punch_process" {
		return h.natPunchProcess(r.Params)
	}
	if r.Method == "export_nat_punch_process" {
		return h.exportNATPunchProcess(r.Params)
	}
	if r.Method == "start_nat_probe" || r.Method == "cancel_nat_probe" {
		probe, ok := h.engine.(interface {
			StartNATProbe(core.NATProbeOptions) error
			CancelNATProbe() error
		})
		if !ok {
			return nil, rpcFault(methodNotFound, "method_not_found", "核心不支持 NAT 检测"), false
		}
		var err error
		if r.Method == "start_nat_probe" {
			params := r.Params
			if noParams(params) {
				params = []byte("{}")
			}
			options, parseErr := core.ParseNATProbeOptions(params)
			if parseErr != nil {
				return nil, rpcFault(invalidParams, "invalid_params", parseErr.Error()), false
			}
			err = probe.StartNATProbe(options)
		} else {
			if !noParams(r.Params) {
				return nil, rpcFault(invalidParams, "invalid_params", "取消检测不接受参数"), false
			}
			err = probe.CancelNATProbe()
		}
		if err != nil {
			return nil, operationFault(err), false
		}
		return accepted, nil, false
	}
	if r.Method == "set_voice_audio" || r.Method == "set_voice_muted" {
		return h.voiceControl(r.Method, r.Params)
	}
	if r.Method == "decode_cli_config" || r.Method == "encode_cli_config" {
		result, fault := exchangeConfig(r.Method, r.Params)
		return result, fault, false
	}
	if r.Method == "start" || r.Method == "apply_config" || r.Method == "validate" {
		cfg, fault := engineRequest(r.Params)
		if fault != nil {
			return nil, fault, false
		}
		var err error
		switch r.Method {
		case "start":
			h.audioID = 0
			err = h.engine.Start(cfg)
		case "apply_config":
			h.audioID = 0
			err = h.engine.ApplyConfig(cfg)
		case "validate":
			return struct {
				Valid bool `json:"valid"`
			}{true}, nil, false
		}
		if err != nil {
			return nil, operationFault(err), false
		}
		return accepted, nil, false
	}
	if r.Method == "snapshot" {
		var params struct {
			DiscoverServices json.RawMessage `json:"discover_services"`
		}
		if !noParams(r.Params) && (!onlyFields(r.Params, "discover_services") || decodeStrict(r.Params, &params) != nil) {
			return nil, rpcFault(invalidParams, "invalid_params", "snapshot 只接受可选的 discover_services 布尔值"), false
		}
		flag := bytes.TrimSpace(params.DiscoverServices)
		if len(flag) != 0 && !bytes.Equal(flag, []byte("true")) && !bytes.Equal(flag, []byte("false")) {
			return nil, rpcFault(invalidParams, "invalid_params", "discover_services 需要布尔值"), false
		}
		if bytes.Equal(flag, []byte("true")) {
			h.engine.RequestServiceDiscovery()
		}
		return snapshotResult{Snapshot: h.engine.Snapshot(), BridgeEventsDropped: h.eventsDropped}, nil, false
	}
	// Unknown methods are reported independently of their params schema.
	switch r.Method {
	case "hello", "stop", "network_changed", "renominate_transports", "shutdown":
	default:
		return nil, rpcFault(methodNotFound, "method_not_found", "方法不存在"), false
	}
	if !noParams(r.Params) {
		return nil, rpcFault(invalidParams, "invalid_params", "此方法省略 params 或传入空对象"), false
	}
	var err error
	switch r.Method {
	case "hello":
		return helloResult{
			BridgeVersion: ProtocolVersion, APIVersion: core.APIVersion, CoreVersion: core.CoreVersion,
			Methods: []string{"hello", "validate", "start", "apply_config", "stop", "snapshot", "network_changed", "renominate_transports", "start_nat_probe", "cancel_nat_probe", "nat_punch_process", "export_nat_punch_process", "decode_cli_config", "encode_cli_config", "set_voice_audio", "set_voice_muted", "shutdown"},
			Limits:  protocolLimits{MaxRequestBytes, MaxConfigBytes, MaxOutputBytes, eventCapacity, responseCapacity, int(writeTimeout / time.Millisecond)},
		}, nil, false
	case "stop":
		h.audioID = 0
		err = h.engine.Stop()
	case "network_changed":
		err = h.engine.NetworkChanged()
	case "renominate_transports":
		err = h.engine.RenominateTransports()
	case "shutdown":
		h.audioID = 0
		if h.listener != nil {
			_ = h.listener.Close()
		}
		err = h.engine.Close()
	}
	if err != nil {
		return nil, operationFault(err), false
	}
	return accepted, nil, r.Method == "shutdown"
}
