package core

import (
	"context"
	"sort"
	"testing"
	"time"
)

func TestVoicePlayoutAbsorbsJitterAndClockSkew(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ticks      int
		period     time.Duration
		delay      func(int) time.Duration
		concealed  uint64
		late       uint64
		rebuffered bool
	}{
		{"constant", 1500, 20 * time.Millisecond, func(int) time.Duration { return 5 * time.Millisecond }, 0, 0, false},
		{"jitter_5_to_50ms", 1500, 20 * time.Millisecond, func(i int) time.Duration { return time.Duration(5+i%4*15) * time.Millisecond }, 0, 0, false},
		{"delay_step_40ms", 1500, 20 * time.Millisecond, func(i int) time.Duration {
			if i < 500 {
				return 5 * time.Millisecond
			}
			return 45 * time.Millisecond
		}, 0, 0, false},
		{"delay_step_80ms", 1500, 20 * time.Millisecond, func(i int) time.Duration {
			if i < 500 {
				return 5 * time.Millisecond
			}
			return 85 * time.Millisecond
		}, 1, 1, true},
		{"capture_1000ppm_slow", 6000, 20020 * time.Microsecond, func(int) time.Duration { return 5 * time.Millisecond }, 0, 0, false},
		{"capture_1000ppm_fast", 6000, 19980 * time.Microsecond, func(int) time.Duration { return 5 * time.Millisecond }, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type arrival struct {
				at       time.Duration
				sequence uint32
			}
			// Keep the source running beyond the measured interval so stream end
			// cannot be mistaken for a clock underrun.
			arrivals := make([]arrival, tc.ticks+16)
			for i := range arrivals {
				arrivals[i] = arrival{time.Duration(i)*tc.period + tc.delay(i), uint32(i)}
			}
			sort.Slice(arrivals, func(i, j int) bool { return arrivals[i].at < arrivals[j].at })
			p := &voicePeer{ctx: context.Background(), codec: constantVoiceCodec(100),
				jitter: newJitterBuffer(voiceJitterLimit), bitrate: newBitrateController()}
			received, played, waits := 0, 0, 0
			for tick := 1; tick <= tc.ticks; tick++ {
				for received < len(arrivals) && arrivals[received].at <= time.Duration(tick)*20*time.Millisecond {
					sequence := arrivals[received].sequence
					p.observePacket(voicePacket{Sequence: sequence, Timestamp: uint64(sequence) * 960, Payload: []byte{1}}, true)
					received++
				}
				samples, ok := p.decodeFrame()
				if ok {
					played++
					if len(samples) != voiceFrameSamples {
						t.Fatalf("playback size=%d", len(samples))
					}
					if tc.concealed == 0 && (samples[0] != 100 || samples[len(samples)-1] != 100) {
						t.Fatal("continuous source was replaced with silence")
					}
				} else if played > 0 {
					waits++
				}
			}
			s := p.snapshot()
			t.Logf("received=%d decoded=%d PLC=%d late=%d rebuffer_ticks=%d", received, s.DecodedFrames, s.ConcealedFrames, s.LateFrames, waits)
			if s.ConcealedFrames != tc.concealed || s.LateFrames != tc.late || s.PacketLoss != 0 || s.DatagramDrops != 0 {
				t.Fatalf("unexpected playback loss: %+v", s)
			}
			if (waits > 0) != tc.rebuffered || waits > voiceJitterLimit || played < tc.ticks-voiceJitterLimit-voiceJitterStart {
				t.Fatalf("playback stalled: played=%d waits=%d", played, waits)
			}
			if pending := received - int(s.DecodedFrames) - int(s.LateFrames); pending < 0 || pending > voiceJitterLimit+2 {
				t.Fatalf("unbounded or discarded audio: pending=%d", pending)
			}
		})
	}
}

func TestVoicePlayoutKeepsPCMContinuous(t *testing.T) {
	for _, depth := range []int{2, 4} {
		b := voicePlayout{ticks: 50, level: float64(depth)}
		var source int16
		decode := func() ([]int16, bool) {
			frame := make([]int16, voiceFrameSamples)
			for i := range frame {
				frame[i] = source
				source++
			}
			return frame, true
		}
		previous := int16(-1)
		for tick := 0; tick < 10; tick++ {
			frame, ok := b.read(depth, voiceJitterStart, decode)
			if !ok || len(frame) != voiceFrameSamples {
				t.Fatal("resampling changed the output frame size")
			}
			for _, sample := range frame {
				if delta := int(sample) - int(previous); delta < 0 || delta > 2 {
					t.Fatalf("PCM discontinuity across packets: %d -> %d", previous, sample)
				}
				previous = sample
			}
		}
		if (depth < voiceJitterStart && previous >= 9599) || (depth > voiceJitterStart && previous <= 9599) {
			t.Fatalf("playback did not follow the clock: depth=%d last_sample=%d", depth, previous)
		}
	}
}

func TestVoiceLateFramesReachSnapshotAndFeedback(t *testing.T) {
	p := &voicePeer{ctx: context.Background(), codec: constantVoiceCodec(100),
		jitter: newJitterBuffer(voiceJitterLimit), bitrate: newBitrateController()}
	for sequence := uint32(0); sequence < 3; sequence++ {
		p.observePacket(voicePacket{Sequence: sequence, Timestamp: uint64(sequence) * 960, Payload: []byte{1}}, true)
	}
	for i := 0; i < 4; i++ {
		p.decodeFrame()
	}
	p.observePacket(voicePacket{Sequence: 3, Timestamp: 3 * 960, Payload: []byte{1}}, true)
	feedback, _ := p.receiveFeedback(time.Now())
	if snapshot := p.snapshot(); snapshot.LateFrames != 1 || feedback.LateFrames != 1 || snapshot.PacketLoss != 0 {
		t.Fatalf("late media was hidden or counted as network loss: snapshot=%+v feedback=%+v", snapshot, feedback)
	}
}
