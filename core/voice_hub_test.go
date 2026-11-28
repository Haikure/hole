package core

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestVoiceHubForwardsEncodedPacketsWithoutCodecOrEcho(t *testing.T) {
	ctx := context.Background()
	r := newVoiceRuntimeWithFactory(ctx, nil, nil, func() (voiceCodec, error) { t.Error("forwarder opened a codec"); return fakeVoiceCodec{}, nil }, Config{DeviceName: "host", Voice: VoiceConfig{Server: "host", ForwardOnly: true}})
	defer r.close()
	links := []*fakeVoiceLink{}
	for _, name := range []string{"a", "b", "c"} {
		link := &fakeVoiceLink{ctx: ctx, sent: make(chan []byte, 8), recv: make(chan []byte, 8)}
		r.bindPeer(name, "transport-"+name, 1, link)
		links = append(links, link)
	}
	packet := voicePacket{Version: voiceHubVersion, Kind: voiceKindMedia, Codec: voiceCodecOpus, Sequence: 42, Timestamp: 960, Payload: []byte{4, 5, 6}}
	data, _ := marshalVoicePacket(packet)
	links[0].recv <- data
	var source uint64
	for _, link := range links[1:] {
		select {
		case data := <-link.sent:
			p, err := parseVoicePacket(data)
			if err != nil || p.Source == 0 || p.Sequence != 42 || p.Timestamp != 960 || string(p.Payload) != "\x04\x05\x06" {
				t.Fatal(p, err)
			}
			if source != 0 && source != p.Source {
				t.Fatal("inconsistent speaker identity")
			}
			source = p.Source
		case <-time.After(time.Second):
			t.Fatal("missing forwarded packet")
		}
	}
	select {
	case <-links[0].sent:
		t.Fatal("echoed own audio")
	default:
	}
	r.mu.Lock()
	old := r.peers["a"]
	r.mu.Unlock()
	packet.Source = source
	r.hub.receive(old, packet)
	if old.datagramDrops.Load() != 1 {
		t.Fatal("accepted forged speaker identity")
	}
	r.unbindPeer("a", links[0])
	packet.Source = 0
	r.hub.receive(old, packet)
	select {
	case <-links[1].sent:
		t.Fatal("forwarded revoked/forged source")
	default:
	}
}

func TestVoiceHubIdleReceiverDoesNotReduceBitrate(t *testing.T) {
	// Drive media and feedback synchronously so a 2.5-second push-to-talk
	// pause can be modeled without sleeping or racing the feedback ticker.
	client := func(name string) (*voiceRuntime, *voicePeer) {
		r := newVoiceRuntimeWithFactory(context.Background(), nil, nil,
			func() (voiceCodec, error) { return fakeVoiceCodec{}, nil },
			Config{DeviceName: name, Voice: VoiceConfig{Server: "host"}})
		ctx, cancel := context.WithCancel(r.ctx)
		peer := &voicePeer{ctx: ctx, cancel: cancel, peerID: "host",
			jitter: newJitterBuffer(voiceJitterLimit), out: make(chan voiceOutbound, 8)}
		r.peers["host"] = peer
		t.Cleanup(r.close)
		return r, peer
	}
	sender, uplink := client("sender")
	receiver, downlink := client("receiver")
	const source = 42
	const receiverID = 84
	deliver := func(sequence uint32) {
		receiver.hub.receive(downlink, voicePacket{Version: voiceHubVersion, Kind: voiceKindMedia,
			Codec: voiceCodecOpus, Source: source, Sequence: sequence, Timestamp: uint64(sequence) * 960, Payload: []byte{1}})
	}
	feedback := func() {
		t.Helper()
		// Drain playback so jitter depth does not affect bitrate adaptation.
		receiver.hub.streams[source].peer.jitter.clear()
		receiver.hub.sendFeedback(downlink)
		select {
		case item := <-downlink.out:
			packet, err := parseVoicePacket(item.packet)
			if err != nil || !item.feedback || packet.Source != source {
				t.Fatalf("invalid feedback: %+v, %v", packet, err)
			}
			// The server routes this report to the speaker with the receiver ID.
			packet.Source = receiverID
			data, err := marshalVoicePacket(packet)
			if err != nil {
				t.Fatal(err)
			}
			sender.hub.receiveFeedback(uplink, data)
		default:
			t.Fatal("missing receiver feedback")
		}
	}
	for sequence := uint32(0); sequence <= 100; sequence++ {
		if sequence != 1 {
			deliver(sequence)
		}
	}
	feedback()
	if got := sender.hub.bitrate.bitrate(); got != voiceStartBitrate {
		t.Fatalf("initial bitrate=%d", got)
	}
	old := receiver.hub.streams[source]
	old.seen = time.Now().Add(-2500 * time.Millisecond)
	sender.hub.loss[receiverID].seen = old.seen
	receiver.hub.expireStreams(time.Now())
	if len(receiver.hub.streams) != 0 || old.peer.ctx.Err() == nil {
		t.Fatal("idle decoder was not reclaimed")
	}
	deliver(101)
	feedback()
	if got := sender.hub.bitrate.bitrate(); got != voiceStartBitrate {
		t.Fatalf("idle receiver reset reduced bitrate to %d", got)
	}
	deliver(102)
	feedback()
	if got := sender.hub.loss[receiverID].rate; got != 0 {
		t.Fatalf("healthy traffic after idle has loss=%v", got)
	}
	// Settle a fresh two-packet gap and verify that rebasing did not disable
	// loss adaptation for later traffic from this receiver.
	for sequence := uint32(105); sequence <= 115; sequence++ {
		deliver(sequence)
	}
	feedback()
	if got := sender.hub.bitrate.bitrate(); got != voiceMinBitrate {
		t.Fatalf("real loss after idle did not reduce bitrate: %d", got)
	}
}

func TestVoiceHubActualWorkerStarAudioAndHostToggle(t *testing.T) {
	url, _ := actualWorkerFixture(t)
	names := []string{"host", "a", "b"}
	engines := make([]*Engine, len(names))
	requests := make([]Request, len(names))
	for i, name := range names {
		engines[i] = NewEngine(Options{RetryNetwork: true})
		t.Cleanup(func() { _ = engines[i].Close() })
		requests[i] = iceFixtureRequest(url, name)
		requests[i].Config.Voice = VoiceConfig{Enabled: true, Group: strings.Repeat("a", 64), Server: "host", ForwardOnly: i == 0}
		if err := engines[i].Start(requests[i]); err != nil {
			t.Fatal(err)
		}
	}
	runtime := func(i int) *voiceRuntime {
		engines[i].mu.Lock()
		c := engines[i].run.ice
		engines[i].mu.Unlock()
		return c.voiceRuntimePtr()
	}
	waitPeers := func() {
		for i, e := range engines {
			count := 1
			if i == 0 {
				count = 2
			}
			waitSnapshot(t, e, func(s Snapshot) bool { return len(s.Voice.Peers) == count && len(runtime(i).snapshot()) == count })
			if i > 0 && e.Snapshot().Voice.Peers[0].PeerID != "host" {
				t.Fatal("client mesh created")
			}
		}
	}
	waitPeers()
	pcm := make([]byte, 1920)
	for i := range pcm {
		pcm[i] = 42
	}
	sequence := int64(0)
	send := func(from, to int) {
		t.Helper()
		before := runtime(to).snapshot()[0].ReceivedFrames
		for n := 0; n < 25; n++ {
			if err := engines[from].PushVoicePCM(sequence, sequence*960, pcm); err != nil {
				t.Fatal(err)
			}
			sequence++
			time.Sleep(20 * time.Millisecond)
		}
		waitSnapshot(t, engines[to], func(s Snapshot) bool {
			return len(s.Voice.Peers) == 1 && s.Voice.Peers[0].ReceivedFrames > before && s.Voice.Peers[0].DecodedFrames > 0
		})
	}
	send(1, 2)
	if runtime(1).snapshot()[0].ReceivedFrames != 0 {
		t.Fatal("sender received its own audio")
	}
	if len(engines[0].PullVoicePCM(4)) != 0 {
		t.Fatal("forward-only host produced audio")
	}
	for _, forwardOnly := range []bool{false, true} {
		previous := runtime(0)
		requests[0].Config.Voice.ForwardOnly = forwardOnly
		if err := engines[0].ApplyConfig(requests[0]); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, engines[0], func(s Snapshot) bool { return runtime(0) != previous && len(runtime(0).snapshot()) == 2 })
		waitPeers()
		send(1, 2)
		if !forwardOnly {
			send(0, 2)
		}
	}
}
