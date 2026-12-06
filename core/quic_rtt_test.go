package core

import (
	"context"
	"testing"
	"time"

	"github.com/apernet/quic-go"
	"github.com/pion/ice/v4"
)

func TestQUICRTTMilliseconds(t *testing.T) {
	for _, tc := range []struct {
		rtt  time.Duration
		want int64
	}{
		{-time.Nanosecond, 0},
		{0, 0},
		{time.Nanosecond, 1},
		{999 * time.Microsecond, 1},
		{time.Millisecond, 1},
		{time.Millisecond + time.Nanosecond, 2},
	} {
		if got := quicRTTMilliseconds(tc.rtt); got != tc.want {
			t.Errorf("RTT %s: got %d ms, want %d", tc.rtt, got, tc.want)
		}
	}
}

func TestPeerRTTUsesActiveQUICConnection(t *testing.T) {
	server, address := newTestTransport(t)
	listener, err := server.Listen(mustTLS(t), iceQUICConfig("direct"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, _ := newTestTransport(t)
	conn, err := client.Dial(ctx, address, mustTLS(t), iceQUICConfig("direct"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseWithError(0, "done")
	accepted, err := listener.Accept(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.CloseWithError(0, "done")
	agent, err := ice.NewAgentWithOptions()
	if err != nil {
		t.Fatal(err)
	}
	defer agent.Close()
	for _, tc := range []struct {
		name    string
		session *quic.Conn
	}{
		{"initiator", conn},
		{"responder", accepted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.session.ConnectionStats().SmoothedRTT <= 0 {
				t.Fatal("QUIC handshake did not produce an RTT sample")
			}
			muxCtx, stop := context.WithCancel(ctx)
			defer stop()
			active := &liveICETransport{mux: &muxPeer{ctx: muxCtx}, session: tc.session}
			p := &icePeer{coordinator: &iceCoordinator{}, online: true, active: active}
			if p.snapshot().RTTMS <= 0 {
				t.Error("fixed transport lost its QUIC RTT")
			}
			// Missing ICE probe statistics must not hide an established QUIC RTT.
			active.agent = agent
			if p.snapshot().RTTMS <= 0 {
				t.Error("ICE transport hid its QUIC RTT while STUN statistics were unavailable")
			}
			p.active = &liveICETransport{mux: &muxPeer{ctx: muxCtx}}
			if p.snapshot().RTTMS != 0 {
				t.Error("new path inherited the previous connection's RTT")
			}
			p.active = active
			stop()
			if p.snapshot().RTTMS != 0 {
				t.Error("closed path reported a live RTT")
			}
		})
	}
}
