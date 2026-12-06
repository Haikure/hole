package main

import (
	"math"
	"sort"
	"time"
)

const trafficWindow = 90 * time.Second

// Each rate applies only to its observed interval. A missing interval or peer
// stays unknown, instead of silently becoming zero traffic.
type trafficFrame struct {
	Start, End time.Time
	Total      trafficSample
	Peers      map[string]trafficSample
}

type trafficBucket struct {
	Start, End time.Time
	Rate       trafficSample
	Seconds    float64
}

type trafficStats struct {
	Average, Peak, Bytes trafficSample
	Seconds              float64
}

func frameRate(frame trafficFrame, peer string) (trafficSample, bool) {
	if peer == "" {
		return frame.Total, true
	}
	rate, ok := frame.Peers[peer]
	return rate, ok
}

// Buckets are anchored to wall-clock boundaries, never to a moving slice
// index. Completed columns retain their values as newer columns arrive.
func trafficBuckets(history []trafficFrame, count int, peer string) []trafficBucket {
	count = max(1, min(90, count))
	step := trafficWindow / time.Duration(count)
	end := time.Time{}
	if len(history) > 0 {
		end = history[len(history)-1].End.Truncate(step)
		if end.Before(history[len(history)-1].End) {
			end = end.Add(step)
		}
	}
	buckets := make([]trafficBucket, count)
	start := end.Add(-trafficWindow)
	for i := range buckets {
		b := &buckets[i]
		b.Start, b.End = start.Add(time.Duration(i)*step), start.Add(time.Duration(i+1)*step)
		for _, frame := range history {
			rate, known := frameRate(frame, peer)
			if !known {
				continue
			}
			seconds := minTime(b.End, frame.End).Sub(maxTime(b.Start, frame.Start)).Seconds()
			if seconds <= 0 {
				continue
			}
			b.Rate.Sent += rate.Sent * seconds
			b.Rate.Received += rate.Received * seconds
			b.Seconds += seconds
		}
		if b.Seconds > 0 {
			b.Rate.Sent /= b.Seconds
			b.Rate.Received /= b.Seconds
		}
	}
	return buckets
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func historyStats(history []trafficFrame, peer string) trafficStats {
	var stats trafficStats
	if len(history) == 0 {
		return stats
	}
	start := history[len(history)-1].End.Add(-trafficWindow)
	for _, frame := range history {
		rate, known := frameRate(frame, peer)
		seconds := frame.End.Sub(maxTime(frame.Start, start)).Seconds()
		if !known || seconds <= 0 {
			continue
		}
		stats.Seconds += seconds
		stats.Bytes.Sent += rate.Sent * seconds
		stats.Bytes.Received += rate.Received * seconds
		stats.Peak.Sent = max(stats.Peak.Sent, rate.Sent)
		stats.Peak.Received = max(stats.Peak.Received, rate.Received)
	}
	if stats.Seconds > 0 {
		stats.Average = trafficSample{stats.Bytes.Sent / stats.Seconds, stats.Bytes.Received / stats.Seconds}
	}
	return stats
}

func (a *desktopApp) trafficPeers() []string {
	seen := map[string]bool{}
	for _, frame := range a.history {
		for peer := range frame.Peers {
			seen[peer] = true
		}
	}
	for _, peer := range a.snapshot.PeerTransports {
		seen[peer.PeerID] = true
	}
	peers := make([]string, 0, len(seen))
	for peer := range seen {
		peers = append(peers, peer)
	}
	sort.Strings(peers)
	return peers
}

func (a *desktopApp) currentPeerRate(peer string) trafficSample {
	var rate trafficSample
	for _, p := range a.snapshot.PeerTransports {
		if p.PeerID == peer {
			r := a.peerRates[transportKey(p)]
			rate.Sent += r.Sent
			rate.Received += r.Received
		}
	}
	return rate
}

// Keep the scale when a peak leaves the window. Expanding it uses binary
// steps so the tick labels remain meaningful in KiB/s and MiB/s.
func (a *desktopApp) trafficScale(key string, peak float64) float64 {
	if a.trafficScales == nil {
		a.trafficScales = map[string]float64{}
	}
	scale := 1024 * math.Pow(2, math.Ceil(math.Log2(max(1024, peak)/1024)))
	a.trafficScales[key] = max(a.trafficScales[key], scale)
	return a.trafficScales[key]
}
