package main

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"hole/core"
)

const routeSteps = 80

// The length table keeps packets at a steady screen speed through a bend.
// Both lanes and their tapered trails use the same route and normals.
type networkRoute struct {
	points    [routeSteps + 1]ui.Point
	normals   [routeSteps + 1]ui.Point
	distances [routeSteps + 1]float32
	length    float32
	relayAt   float32
}

type routeAnimation struct {
	appeared, last time.Time
	online         bool
	focus          float32
	opacity        float32
	sent, received packetStream
}

type routePacket struct {
	progress, speed, rate float64
}

type packetStream struct {
	packets []routePacket
	until   float64
}

// Emission follows current traffic. Every packet already emitted keeps its
// own speed and lifetime until it reaches the far end of the complete route.
func (s *packetStream) advance(dt, rate float64, length float32, emit bool) {
	alive := s.packets[:0]
	for _, packet := range s.packets {
		if packet.progress >= 1 {
			continue
		}
		packet.progress = min(1, packet.progress+dt*packet.speed/float64(max(80, length)))
		alive = append(alive, packet)
	}
	s.packets = alive
	count := packetCount(rate)
	if !emit || count == 0 {
		s.until = 0
		return
	}
	speed := 65 + min(105, math.Log10(1+rate)*17)
	interval := float64(max(80, length)) / speed / float64(count)
	s.until -= dt
	for s.until <= 0 {
		s.packets = append(s.packets, routePacket{speed: speed, rate: rate})
		s.until += interval
	}
}

func cubicPoint(t float32, a, b, c, d ui.Point) ui.Point {
	u := 1 - t
	return ui.Point{X: u*u*u*a.X + 3*u*u*t*b.X + 3*u*t*t*c.X + t*t*t*d.X, Y: u*u*u*a.Y + 3*u*u*t*b.Y + 3*u*t*t*c.Y + t*t*t*d.Y}
}

func routeGeometry(start, end ui.Point, hub *ui.Point) networkRoute {
	var route networkRoute
	leg := func(t float32, from, to ui.Point, bend float32) ui.Point {
		dx, dy := to.X-from.X, to.Y-from.Y
		return cubicPoint(t, from, ui.Point{X: from.X + dx*.36, Y: from.Y + dy*.08 + bend}, ui.Point{X: to.X - dx*.34, Y: to.Y - dy*.10 + bend}, to)
	}
	for i := range route.points {
		t := float32(i) / routeSteps
		if hub == nil {
			route.points[i] = leg(t, start, end, 0)
		} else if t <= .5 {
			route.points[i] = leg(t*2, start, *hub, 10)
		} else {
			route.points[i] = leg((t-.5)*2, *hub, end, 0)
		}
		if i > 0 {
			p, previous := route.points[i], route.points[i-1]
			route.length += float32(math.Hypot(float64(p.X-previous.X), float64(p.Y-previous.Y)))
			route.distances[i] = route.length
		}
	}
	for i := range route.points {
		before, after := route.points[max(0, i-1)], route.points[min(routeSteps, i+1)]
		x, y := after.X-before.X, after.Y-before.Y
		length := max(float32(1), float32(math.Hypot(float64(x), float64(y))))
		route.normals[i] = ui.Point{X: -y / length, Y: x / length}
	}
	route.relayAt = route.distances[routeSteps/2] / max(1, route.length)
	return route
}

// RelayDevice is authoritative. Reuse its visible node; do not invent a TURN
// server or attribute the endpoint's end-to-end RTT to either individual hop.
func relayNode(peer core.PeerTransportSnapshot, peers []core.PeerTransportSnapshot, r ui.Rect, start, end ui.Point) (ui.Point, int) {
	return relayNodeAt(peer, peers, topologyPositions, r, start, end)
}

func relayNodeAt(peer core.PeerTransportSnapshot, peers []core.PeerTransportSnapshot, positions []ui.Point, r ui.Rect, start, end ui.Point) (ui.Point, int) {
	if peer.PathType == "peer_relay" && peer.RelayDevice != "" {
		for i, candidate := range peers {
			if i >= len(positions) {
				break
			}
			if candidate.PeerID == peer.RelayDevice && candidate.PeerID != peer.PeerID {
				pos := positions[i]
				return ui.Point{X: r.X + r.W*pos.X, Y: r.Y + r.H*pos.Y}, i
			}
		}
	}
	return ui.Point{X: start.X + (end.X-start.X)*.52, Y: start.Y + (end.Y-start.Y)*.45 - r.H*.055}, -1
}

func (r *networkRoute) at(fraction, lane float32) (ui.Point, ui.Point) {
	distance := max(0, min(1, fraction)) * r.length
	i := max(1, min(routeSteps, sort.Search(len(r.distances), func(i int) bool { return r.distances[i] >= distance })))
	f := (distance - r.distances[i-1]) / max(.001, r.distances[i]-r.distances[i-1])
	a, b := r.points[i-1], r.points[i]
	na, nb := r.normals[i-1], r.normals[i]
	normal := ui.Point{X: na.X + (nb.X-na.X)*f, Y: na.Y + (nb.Y-na.Y)*f}
	return ui.Point{X: a.X + (b.X-a.X)*f + normal.X*lane, Y: a.Y + (b.Y-a.Y)*f + normal.Y*lane}, normal
}

func (r *networkRoute) path(lane float32) ui.Path {
	var path ui.Path
	for i, point := range r.points {
		normal := r.normals[i]
		x, y := point.X+normal.X*lane, point.Y+normal.Y*lane
		if i == 0 {
			path.MoveTo(x, y)
		} else {
			path.LineTo(x, y)
		}
	}
	return path
}

func routeOnline(state string) bool {
	return state == "active" || state == "connected" || state == "switching"
}

func routePending(state string) bool {
	switch state {
	case "authenticating", "connecting", "reconnecting", "negotiating", "gathering", "waiting", "switching":
		return true
	}
	return false
}

func cycle(value float64) float64 { return value - math.Floor(value) }

func (m *routeAnimation) advance(now time.Time, online, reduced bool, emphasis, opacity float32, rate trafficSample, length float32) float32 {
	if online && !m.online {
		m.appeared = now
	}
	m.online = online
	dt := max(0, min(.25, now.Sub(m.last).Seconds()))
	m.last = now
	blend := 1 - math.Exp(-dt*9)
	if reduced {
		blend = 1
	}
	if !online {
		rate = trafficSample{}
	}
	m.focus += (emphasis - m.focus) * float32(blend)
	m.opacity += (opacity - m.opacity) * float32(blend)
	progress := max(0, min(1, float32(now.Sub(m.appeared).Seconds()/.95)))
	if reduced {
		m.sent, m.received = packetStream{}, packetStream{}
		return 1
	}
	emit := online && progress >= 1
	m.sent.advance(dt, rate.Sent, length, emit)
	m.received.advance(dt, rate.Received, length, emit)
	return 1 - (1-progress)*(1-progress)*(1-progress)
}

func diagramDisc(p *ui.Painter, point ui.Point, radius float32, color ui.Color) {
	p.Fill(ui.Rect{X: point.X - radius, Y: point.Y - radius, W: radius * 2, H: radius * 2}, color, radius)
}

func diagramRing(p *ui.Painter, point ui.Point, radius, width, from, to float32, color ui.Color) {
	var ring ui.Path
	ring.Circle(point.X, point.Y, radius).Trim(from, min(1, to))
	p.StrokePath(&ring, width, color)
	if to > 1 {
		p.StrokePath(ring.Trim(0, to-1), width, color)
	}
}

func packetCount(rate float64) int {
	if rate < 32 {
		return 0
	}
	return 1 + min(2, int(math.Log2(1+rate/65_000)))
}

func drawRoutePackets(p *ui.Painter, route *networkRoute, packets []routePacket, lane float32, reverse bool, color ui.Color) {
	for _, packet := range packets {
		head := float32(packet.progress)
		if reverse {
			head = 1 - head
		}
		trail := (28 + min(32, float32(math.Log10(1+packet.rate)*5))) / max(80, route.length)
		tail := max(0, head-trail)
		if reverse {
			tail = min(1, head+trail)
		}
		fade := min(1, float32(packet.progress)/.025)
		color := color.Alpha(fade)
		var ribbon ui.Path
		for side := 0; side < 2; side++ {
			for j := 0; j <= 10; j++ {
				s := float32(j) / 10
				if side == 1 {
					s = 1 - s
				}
				q, normal := route.at(tail+(head-tail)*s, lane)
				width := (.15 + 1.6*s*s) * float32(1-side*2)
				x, y := q.X+normal.X*width, q.Y+normal.Y*width
				if side == 0 && j == 0 {
					ribbon.MoveTo(x, y)
				} else {
					ribbon.LineTo(x, y)
				}
			}
		}
		ribbon.Close()
		end, _ := route.at(head, lane)
		begin, _ := route.at(tail, lane)
		angle := float32(math.Atan2(float64(end.X-begin.X), -float64(end.Y-begin.Y)) * 180 / math.Pi)
		p.FillPathGradient(&ribbon, ui.LinearGradient{From: color.Alpha(.03), To: color, Angle: angle})
		diagramDisc(p, end, 4.7, color.Alpha(.12))
		diagramDisc(p, end, 2, color)
	}
}

func routeName(name string) string {
	runes := []rune(name)
	if len(runes) > 23 {
		return string(runes[:21]) + "…"
	}
	return name
}

func routeRTT(peer core.PeerTransportSnapshot) string {
	if peer.State == "authenticating" {
		return "验证中"
	}
	if !routeOnline(peer.State) {
		if routePending(peer.State) {
			return "正在协商路径"
		}
		return "等待连接"
	}
	if peer.RTTMS <= 0 {
		return pathLabel(peer.PathType) + " · 测量中"
	}
	return fmt.Sprintf("%s · %d ms", pathLabel(peer.PathType), peer.RTTMS)
}

func (a *desktopApp) networkDiagram(c *ui.Context, expanded bool) {
	if expanded {
		height := max(float32(430), float32(len(a.snapshot.PeerTransports))*100+110)
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Height(height).Children(func() { a.drawNetworkDiagram(c, true) })
		})
		return
	}
	a.drawNetworkDiagram(c, false)
}

func diagramPositions(count int, expanded bool) []ui.Point {
	if count <= 3 {
		return topologyPositions
	}
	if !expanded {
		count = min(count, len(topologyPositions))
	}
	positions := make([]ui.Point, count)
	for i := range positions {
		positions[i] = ui.Point{X: .78, Y: (float32(i) + .7) / (float32(count) + .4)}
	}
	return positions
}

func (a *desktopApp) drawNetworkDiagram(c *ui.Context, expanded bool) {
	peers := append([]core.PeerTransportSnapshot(nil), a.snapshot.PeerTransports...)
	positions := diagramPositions(len(peers), expanded)
	look, reduced := a.appearance(), a.reduceMotion
	if a.routeAnimations == nil {
		a.routeAnimations = map[string]*routeAnimation{}
	}
	live := make(map[string]bool, len(peers))
	for _, peer := range peers {
		live[transportKey(peer)] = true
	}
	for key := range a.routeAnimations {
		if !live[key] {
			delete(a.routeAnimations, key)
		}
	}
	hovered := make([]bool, len(peers))
	localHovered := false
	graph := ui.Box(c).Grow(1).FillWidth().Clip()
	graph.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Clip(r, 0, func() {
			mini := r.H < 240
			for y := r.Y + 42; y < r.Y+r.H-20; y += 14 {
				for x := r.X + 20; x < r.X+r.W-20; x += 14 {
					p.Fill(ui.Rect{X: x, Y: y, W: 1, H: 1}, hair(look).Alpha(.65), .5)
				}
			}
			if !mini || len(peers) > len(positions) {
				summary := fmt.Sprintf("%d 条设备路径 · 实时传输", len(peers))
				if len(peers) > len(positions) {
					summary = fmt.Sprintf("剩余 %d 台 · 点击板块展开", len(peers)-len(positions))
				}
				p.Text(r.X+26, r.Y+14, summary, 12, muted(look))
				if r.W >= 700 {
					p.Icon(iconArrow, ui.Rect{X: r.X + r.W - 170, Y: r.Y + 15, W: 18, H: 12}, ink(look).Alpha(.75))
					p.Text(r.X+r.W-146, r.Y+14, "发送", 10, muted(look))
					p.Icon(iconBack, ui.Rect{X: r.X + r.W - 94, Y: r.Y + 15, W: 18, H: 12}, muted(look))
					p.Text(r.X+r.W-70, r.Y+14, "接收", 10, muted(look))
				}
			}
			start := ui.Point{X: r.X + r.W*.20, Y: r.Y + r.H*.51}
			if len(peers) == 0 {
				start.X = r.X + r.W*.30
				p.Text(start.X+38, start.Y-12, "等待房间中的其他设备", 16, muted(look))
				p.Text(start.X+38, start.Y+14, "加入同一个房间，设备路径会在这里出现。", 12, muted(look))
			}
			type endpoint struct {
				peer            core.PeerTransportSnapshot
				route           networkRoute
				motion          *routeAnimation
				color           ui.Color
				reveal, opacity float32
				relayIndex      int
			}
			var endpoints []endpoint
			now := p.Now()
			clock := float64(now.UnixMilli()%240_000) / 1000
			moving := false
			for i, peer := range peers {
				if i == len(positions) {
					break
				}
				pos := positions[i]
				end := ui.Point{X: r.X + r.W*pos.X, Y: r.Y + r.H*pos.Y}
				relay := peer.PathType == "relay" || peer.PathType == "peer_relay"
				var hub *ui.Point
				relayIndex := -1
				if relay {
					point, index := relayNodeAt(peer, peers, positions, r, start, end)
					hub, relayIndex = &point, index
				}
				route := routeGeometry(start, end, hub)
				key := transportKey(peer)
				motion := a.routeAnimations[key]
				if motion == nil {
					motion = &routeAnimation{appeared: now.Add(time.Duration(i) * 70 * time.Millisecond), last: now, online: routeOnline(peer.State), opacity: 1}
					a.routeAnimations[key] = motion
				}
				selected := a.metricPeerID == peer.PeerID && (a.metricTransportID == "" || a.metricTransportID == peer.TransportID)
				emphasis, opacity := float32(0), float32(1)
				if selected {
					emphasis = 1
				} else if hovered[i] {
					emphasis = .65
				}
				if a.metricPeer() != nil && !selected && !hovered[i] {
					opacity = .47
				}
				reveal := motion.advance(now, routeOnline(peer.State), reduced, emphasis, opacity, a.peerRates[key], route.length)
				col := identityColor(peer.PeerID, look)
				if !routeOnline(peer.State) {
					col = muted(look)
				}
				col = col.Alpha(motion.opacity)
				lane := float32(2.6)
				if mini {
					lane = 1.8
				}
				base := route.path(0)
				p.StrokePath(base.Trim(0, reveal), 10+motion.focus*4, col.Alpha(.075+motion.focus*.045))
				outbound, inbound := route.path(-lane), route.path(lane)
				if routeOnline(peer.State) {
					p.StrokePath(outbound.Trim(0, reveal), 1.3+motion.focus*.35, col.Alpha(.68+motion.focus*.18))
					p.StrokePath(inbound.Trim(0, reveal), 1.15+motion.focus*.35, col.Alpha(.44+motion.focus*.20))
					if relay {
						p.StrokePath(base.Dash(0, 1, 9), .8, col.Alpha(.35))
					}
				} else {
					offset := float32(0)
					if routePending(peer.State) && !reduced {
						offset = -float32(cycle(clock/1.7)) * 24
					}
					p.StrokePath(base.Dash(offset, 4, 8), 1.5, col.Alpha(.48))
				}
				if !reduced {
					drawRoutePackets(p, &route, motion.sent.packets, -lane, false, col)
					drawRoutePackets(p, &route, motion.received.packets, lane, true, col.Mix(paper(look), .10))
				}
				moving = moving || routeOnline(peer.State) || routePending(peer.State) || len(motion.sent.packets)+len(motion.received.packets) > 0 || reveal < 1 || math.Abs(float64(motion.focus-emphasis)) > .002 || math.Abs(float64(motion.opacity-opacity)) > .002
				endpoints = append(endpoints, endpoint{peer, route, motion, col, reveal, motion.opacity, relayIndex})
			}
			for index, node := range endpoints {
				peer, route, motion, col := node.peer, &node.route, node.motion, node.color
				col = col.Alpha(.3 + .7*node.reveal)
				end := route.points[routeSteps]
				if peer.PathType == "relay" || peer.PathType == "peer_relay" && node.relayIndex < 0 {
					hub, _ := route.at(route.relayAt, 0)
					diagramDisc(p, hub, 14, paper(look))
					p.Fill(ui.Rect{X: hub.X - 11, Y: hub.Y - 11, W: 22, H: 22}, col.Alpha(.14), 6)
					icon := iconServer
					if peer.PathType == "peer_relay" {
						icon = a.deviceIcon(peer.RelayDevice, "")
					}
					p.Icon(icon, ui.Rect{X: hub.X - 7, Y: hub.Y - 7, W: 14, H: 14}, col)
					if !mini {
						protocol := valueOr(peer.LocalRelayProtocol, valueOr(peer.RelayProtocol, peer.RemoteRelayProtocol))
						name := "TURN"
						if protocol != "" {
							name += " / " + strings.ToUpper(protocol)
						}
						if peer.PathType == "peer_relay" {
							name = "设备中继 · " + routeName(valueOr(peer.RelayDevice, "名称未上报"))
						}
						width := min(r.W*.55, max(float32(78), float32(len([]rune(name)))*7))
						p.Fill(ui.Rect{X: hub.X - width/2, Y: hub.Y + 15, W: width, H: 19}, paper(look), 6)
						p.Text(hub.X-width/2+6, hub.Y+19, name, 9, col)
					}
				}
				diagramDisc(p, end, 18+motion.focus*5, col.Alpha(.07))
				diagramDisc(p, end, 14+motion.focus*2, col.Alpha(.14))
				diagramDisc(p, end, 11, paper(look))
				p.Icon(a.deviceIcon(peer.PeerID, peer.Platform), ui.Rect{X: end.X - 8, Y: end.Y - 8, W: 16, H: 16}, col)
				if !reduced {
					for _, packet := range motion.sent.packets {
						if packet.progress >= .82 {
							pulse := float32((packet.progress - .82) / .18)
							diagramRing(p, end, 10+pulse*14, 1.25*(1-pulse), 0, 1, col.Alpha((1-pulse)*.5))
						}
					}
				}
				if motion.focus > .01 {
					phase := float32(cycle(clock / 4.8))
					if reduced {
						phase = .12
					}
					diagramRing(p, end, 16+motion.focus*2, 1.7, phase, phase+.32, col.Alpha(motion.focus*.9))
				}
				pos := positions[index]
				labelRight := pos.Y > .65 && pos.X < .77
				if mini {
					x, y := end.X-112, end.Y+10
					if labelRight {
						x, y = end.X+20, end.Y-7
					}
					p.Text(x, y, routeName(peer.PeerID), 10, ink(look).Alpha(.8))
				} else {
					x, y := end.X-124, end.Y-49
					if labelRight {
						x, y = end.X+22, end.Y-18
					} else if pos.Y > .65 {
						y = end.Y + 18
					}
					if peer.PathType == "peer_relay" && !labelRight && pos.Y <= .65 {
						x, y = end.X-210, end.Y-60
					}
					if len(peers) > 3 {
						x, y = end.X-180, end.Y-40
						if !expanded {
							y = end.Y - 25
						}
					}
					p.Text(x, y, routeName(peer.PeerID), 13, ink(look).Alpha(.75+.25*node.opacity))
					p.Text(x, y+21, routeRTT(peer), 10, muted(look))
					if peer.PathType == "peer_relay" {
						via := "经 " + routeName(valueOr(peer.RelayDevice, "未上报设备")) + " · 端到端 RTT"
						p.Text(x, y+39, via, 9, col)
					}
					if expanded {
						rate := a.peerRates[transportKey(peer)]
						rateY := end.Y + 23
						if labelRight || pos.Y > .65 {
							rateY = y + 42
						}
						if peer.PathType == "peer_relay" {
							rateY = max(rateY, y+57)
						}
						p.Text(x, rateY, fmt.Sprintf("↑ %s/s  ↓ %s/s", formatBytes(uint64(rate.Sent)), formatBytes(uint64(rate.Received))), 10, col)
					}
				}
			}
			for _, node := range endpoints {
				if node.peer.PathType != "peer_relay" || node.relayIndex < 0 {
					continue
				}
				hub, _ := node.route.at(node.route.relayAt, 0)
				p.Fill(ui.Rect{X: hub.X - 13, Y: hub.Y - 13, W: 26, H: 26}, paper(look), 8)
				p.Fill(ui.Rect{X: hub.X - 10, Y: hub.Y - 10, W: 20, H: 20}, node.color.Alpha(.18), 6)
				p.Icon(a.deviceIcon(node.peer.RelayDevice, ""), ui.Rect{X: hub.X - 7, Y: hub.Y - 7, W: 14, H: 14}, node.color)
				if !mini {
					p.Text(hub.X+22, hub.Y-6, "转发节点", 9, node.color)
				}
			}
			breath := float32(.5 + .5*math.Sin(clock*2*math.Pi/3.8))
			if reduced || len(peers) == 0 {
				breath = 0
			}
			diagramDisc(p, start, 26+breath*4, accent(look).Alpha(.04+breath*.025))
			diagramDisc(p, start, 21, paper(look))
			size := float32(16)
			if localHovered {
				size = 18
			}
			diagramDisc(p, start, size, ink(look))
			p.Icon(platformIcon(a.snapshot.Platform), ui.Rect{X: start.X - 9, Y: start.Y - 9, W: 18, H: 18}, paper(look))
			if !mini {
				p.Text(start.X-13, start.Y+29, "本机", 12, ink(look))
				p.Text(start.X-27, start.Y+49, "带宽总览", 9, muted(look))
				legend := fmt.Sprintf("ICE 直连 %d     中继路径 %d", pathCount(a.snapshot, "direct"), relayCount(a.snapshot))
				p.Text(r.X+26, r.Y+r.H-26, legend+" · 点击设备看 RTT，点击本机看带宽", 10, muted(look))
			}
			if moving && !reduced {
				fps := float32(30)
				if p.Accelerated() {
					fps = 60
				}
				p.AnimationFrameRate(fps)
			}
		})
	})
	graph.Children(func() {
		for i, peer := range peers {
			if i == len(positions) {
				break
			}
			pos := positions[i]
			x, y, width := float32(-130), float32(-57), float32(154)
			if pos.Y > .65 && pos.X < .77 {
				x, y, width = -23, -30, 180
			} else if pos.Y > .65 {
				y = -20
			} else if peer.PathType == "peer_relay" {
				x, y, width = -216, -68, 240
			}
			if len(peers) > 3 {
				x, y, width = -186, -48, 210
				if !expanded {
					y = -32
				}
			}
			button := ui.ButtonBase(c.Key("metric-node-"+peer.TransportID)).Absolute().LeftPercent(pos.X*100).TopPercent(pos.Y*100).Size(width, 94).Translate(x, y).
				Label("设备节点 " + peer.PeerID).OnClick(func() {
				a.metricPeerID, a.metricTransportID = peer.PeerID, peer.TransportID
				if !expanded {
					a.boardFocus = ""
					if len(peers) > len(topologyPositions) {
						a.boardFocus = "map"
					}
				}
			})
			if len(peers) > 3 && !expanded {
				button.HeightPercent(100 / float32(len(positions)+1))
			}
			hovered[i] = button.Hovered()
		}
		localX := float32(20)
		if len(peers) == 0 {
			localX = 30
		}
		button := ui.ButtonBase(c.Key("metric-local-node")).Absolute().LeftPercent(localX).TopPercent(51).Size(72, 104).Translate(-35, -35).
			Label("本机节点").OnClick(func() {
			a.metricPeerID, a.metricTransportID = "", ""
			if !expanded {
				a.boardFocus = ""
			}
		})
		localHovered = button.Hovered()
	})
}
