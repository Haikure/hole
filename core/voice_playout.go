package core

import "math"

// voicePlayout follows small capture/playback clock differences without
// discarding whole Opus packets or inserting repeated PLC frames. It belongs
// exclusively to the runtime playback goroutine, just like the decoder.
type voicePlayout struct {
	samples  [voiceFrameSamples * 3]int16
	length   int
	fraction float64
	level    float64
	ticks    uint64
}

func (b *voicePlayout) read(depth, target int, decode func() ([]int16, bool)) ([]int16, bool) {
	if b.ticks == 0 {
		b.level = float64(target)
	}
	queued := float64(depth) + (float64(b.length)-b.fraction)/voiceFrameSamples
	// Smooth over about two seconds. A single arrival burst is not clock skew.
	b.level += (queued - b.level) * 0.01
	step := 1.0
	if b.ticks >= 50 {
		step += max(-0.005, min(0.005, (b.level-float64(target))*0.002))
	}
	if step == 1 && b.fraction == 0 && b.length == 0 {
		frame, ok := decode()
		if ok {
			b.ticks++
		} else {
			b.ticks = 0
		}
		return frame, ok
	}
	advance := b.fraction + step*voiceFrameSamples
	consumed := int(advance)
	last := b.fraction + step*(voiceFrameSamples-1)
	required := max(consumed, int(math.Ceil(last))+1)
	for b.length < required {
		frame, ok := decode()
		if !ok {
			b.ticks = 0
			return nil, false
		}
		b.length += copy(b.samples[b.length:], frame)
	}
	output := make([]int16, voiceFrameSamples)
	for i := range output {
		position := b.fraction + float64(i)*step
		index := int(position)
		value := float64(b.samples[index])
		if fraction := position - float64(index); fraction > 0 {
			value += (float64(b.samples[index+1]) - value) * fraction
		}
		output[i] = int16(math.Round(value))
	}
	b.length -= consumed
	copy(b.samples[:], b.samples[consumed:consumed+b.length])
	b.fraction = advance - float64(consumed)
	b.ticks++
	return output, true
}
