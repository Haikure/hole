package core

import (
	"context"
	"math/rand/v2"
	"time"
)

// voiceHub forwards encoded MC world audio. Ordinary room voice never enters
// this path. The runtime mutex protects routing, receiver and feedback maps;
// encoding belongs exclusively to the capture goroutine.
type voiceHub struct {
	r                            *voiceRuntime
	serverID                     string
	server, forwardOnly          bool
	sourceID                     uint64
	encoder                      voiceCodec
	bitrate                      *bitrateController
	sequence                     uint32
	timestamp, previousTimestamp uint64
	haveTimestamp                bool
	streams                      map[uint64]*voiceHubStream
	loss                         map[uint64]*voiceHubLoss
}

type voiceHubStream struct {
	peer *voicePeer
	seen time.Time
}

type voiceHubLoss struct {
	window voiceLossWindow
	seen   time.Time
	rate   float64
	jitter int
}

func newVoiceSourceID() uint64 {
	for {
		if id := rand.Uint64(); id != 0 {
			return id
		}
	}
}

func newVoiceHub(r *voiceRuntime, cfg Config) *voiceHub {
	return &voiceHub{r: r, serverID: cfg.Voice.Server, server: cfg.DeviceName == cfg.Voice.Server,
		forwardOnly: cfg.Voice.ForwardOnly, sourceID: newVoiceSourceID(), bitrate: newBitrateController(),
		streams: map[uint64]*voiceHubStream{}, loss: map[uint64]*voiceHubLoss{}}
}

func (h *voiceHub) enqueue(p *voicePeer, packet voicePacket) {
	data, err := marshalVoicePacket(packet)
	if err != nil {
		p.datagramDrops.Add(1)
		return
	}
	p.enqueueOutbound(voiceOutbound{packet: data, feedback: packet.Kind == voiceKindFeedback, enqueued: time.Now()})
}

func (h *voiceHub) capture(frame PCMFrame) {
	if h.forwardOnly {
		return
	}
	if h.encoder == nil {
		var err error
		h.encoder, err = h.r.codecFactory()
		if err != nil {
			return
		}
	}
	payload, err := h.encoder.Encode(frame.Samples, h.bitrate.bitrate())
	if err != nil {
		return
	}
	if h.haveTimestamp {
		step := uint64(1)
		if frame.Timestamp > h.previousTimestamp {
			step = max(step, (frame.Timestamp-h.previousTimestamp)/uint64(voiceFrameSamples))
		}
		h.timestamp += step * uint64(voiceFrameSamples)
	}
	h.previousTimestamp, h.haveTimestamp = frame.Timestamp, true
	packet := voicePacket{Version: voiceHubVersion, Kind: voiceKindMedia, Codec: voiceCodecOpus, Sequence: h.sequence, Timestamp: h.timestamp, Payload: payload}
	h.sequence++
	if h.server {
		packet.Source = h.sourceID
	}
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	for _, peer := range h.r.peers {
		h.enqueue(peer, packet)
	}
}

func (h *voiceHub) receive(from *voicePeer, packet voicePacket) {
	if packet.Version != voiceHubVersion {
		from.datagramDrops.Add(1)
		return
	}
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	if h.r.closed || h.r.peers[from.peerID] != from {
		return
	}
	if h.server {
		// The authenticated uplink determines identity. A client cannot choose
		// another speaker's stream or ask us to forward already forwarded data.
		if packet.Source != 0 {
			from.datagramDrops.Add(1)
			return
		}
		from.observePacket(packet, !h.forwardOnly)
		packet.Source = from.sourceID
		for _, peer := range h.r.peers {
			if peer != from {
				h.enqueue(peer, packet)
			}
		}
		return
	}
	if packet.Source == 0 {
		from.datagramDrops.Add(1)
		return
	}
	h.expireStreams(time.Now())
	stream := h.streams[packet.Source]
	if stream == nil {
		// Bound decoder allocation even if the server sends arbitrary IDs.
		if len(h.streams) >= voicePeerLimit*2 {
			from.datagramDrops.Add(1)
			return
		}
		codec, err := h.r.codecFactory()
		if err != nil {
			from.setError(err)
			return
		}
		ctx, cancel := context.WithCancel(from.ctx)
		peer := &voicePeer{ctx: ctx, cancel: cancel, codec: codec, jitter: newJitterBuffer(voiceJitterLimit)}
		stream = &voiceHubStream{peer: peer}
		h.streams[packet.Source] = stream
	}
	stream.seen = time.Now()
	stream.peer.observePacket(packet, true)
	from.received.Add(1)
}

func (h *voiceHub) clearStreams() {
	for _, stream := range h.streams {
		stream.peer.cancel()
	}
	clear(h.streams)
	clear(h.loss)
}

func (h *voiceHub) expireStreams(now time.Time) {
	for id, stream := range h.streams {
		if now.Sub(stream.seen) > 2*time.Second {
			stream.peer.cancel()
			delete(h.streams, id)
		}
	}
}

// Called with the runtime lock, just like the ordinary peer list snapshot.
func (h *voiceHub) playbackPeers() []*voicePeer {
	h.expireStreams(time.Now())
	peers := make([]*voicePeer, 0, len(h.streams))
	for _, stream := range h.streams {
		peers = append(peers, stream.peer)
	}
	return peers
}

func (h *voiceHub) sendFeedback(to *voicePeer) {
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	if h.r.closed || h.r.peers[to.peerID] != to {
		return
	}
	send := func(source uint64, peer *voicePeer) {
		feedback, ok := peer.receiveFeedback(time.Now())
		if !ok {
			return
		}
		h.enqueue(to, voicePacket{Version: voiceHubVersion, Kind: voiceKindFeedback, Source: source,
			Sequence: feedback.HighestSequence, Timestamp: uint64(time.Now().UnixMilli()), Payload: marshalVoiceFeedback(feedback)})
	}
	if h.server {
		send(0, to)
	} else {
		for id, stream := range h.streams {
			send(id, stream.peer)
		}
	}
}

func (h *voiceHub) receiveFeedback(from *voicePeer, data []byte) {
	packet, err := parseVoicePacket(data)
	if err != nil || packet.Version != voiceHubVersion || packet.Kind != voiceKindFeedback {
		return
	}
	feedback, err := parseVoiceFeedback(packet.Payload)
	if err != nil {
		return
	}
	h.r.mu.Lock()
	defer h.r.mu.Unlock()
	if h.r.closed || h.r.peers[from.peerID] != from {
		return
	}
	id := packet.Source
	if h.server {
		if id == 0 {
			return
		}
		if id != h.sourceID {
			for _, peer := range h.r.peers {
				if peer != from && peer.sourceID == id {
					packet.Source = from.sourceID
					h.enqueue(peer, packet)
					return
				}
			}
			return
		}
		id = from.sourceID
	}
	// Each receiver reports independent cumulative counters. Adapt the single
	// encoder to the worst recent path, without mixing different loss windows.
	now := time.Now()
	for key, value := range h.loss {
		if now.Sub(value.seen) > 3*time.Second {
			delete(h.loss, key)
		}
	}
	value := h.loss[id]
	if value == nil {
		if len(h.loss) >= voicePeerLimit*2 {
			return
		}
		value = &voiceHubLoss{}
		h.loss[id] = value
	}
	rate, advanced := value.window.observe(feedback)
	if !advanced {
		return
	}
	value.seen, value.rate, value.jitter = now, rate, int(feedback.JitterDepth)
	worst, jitter := float64(0), 0
	for _, value := range h.loss {
		worst = max(worst, value.rate)
		jitter = max(jitter, value.jitter)
	}
	h.bitrate.update(now, bitrateFeedback{LossRate: worst, JitterDepth: jitter, TargetJitter: voiceJitterLimit - 1, QueueDepth: len(from.out)})
}

func (h *voiceHub) addSnapshot(s *VoicePeerSnapshot) {
	s.Bitrate = h.bitrate.bitrate()
	if h.server {
		return
	}
	for _, stream := range h.streams {
		s.DecodedFrames += stream.peer.decoded.Load()
		s.ConcealedFrames += stream.peer.concealed.Load()
		s.PacketLoss += stream.peer.lost.Load()
		s.LateFrames += stream.peer.lateFrames.Load()
		if voiceRecently(stream.peer.lastDecoded.Load()) {
			if s.MediaState == "sending" || s.MediaState == "active" {
				s.MediaState = "active"
			} else {
				s.MediaState = "receiving"
			}
		}
	}
}
