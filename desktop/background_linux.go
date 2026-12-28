package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"hole/core"
)

// ServeBackground keeps one engine alive while its UI is disconnected. The abstract
// socket is also the single-instance lock and disappears on process exit.
func ServeBackground(ctx context.Context, id string, platform core.DevicePlatform) error {
	if !ValidBackgroundID(id) || !platform.Valid() {
		return errors.New("无效的后台核心实例")
	}
	addr := &net.UnixAddr{Name: fmt.Sprintf("@hole-core-%d-%s", os.Geteuid(), id), Net: "unix"}
	listener, err := net.ListenUnix("unix", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	// Do not orphan a newly launched process if the UI dies before attaching.
	if err := listener.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	backend := core.NewEngine(core.Options{RetryNetwork: true, DevicePlatform: platform})
	defer backend.Close()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return err
		}
		if !sameUser(conn) {
			conn.Close()
			continue
		}
		if err := listener.SetDeadline(time.Time{}); err != nil {
			conn.Close()
			return err
		}
		// The new UI requests a snapshot. Do not replay stale state transitions
		// or inherit any partial frames and pending responses from the last UI.
		events := backend.Events()
		for range len(events) {
			<-events
		}
		h := host{engine: backend, listener: listener}
		_ = h.serve(ctx, conn, conn, writeTimeout)
		if ctx.Err() != nil || !backend.Snapshot().RunRequested {
			return nil
		}
	}
}

func sameUser(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var allowed bool
	err = raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		allowed = err == nil && cred.Uid == uint32(os.Geteuid())
	})
	return err == nil && allowed
}
