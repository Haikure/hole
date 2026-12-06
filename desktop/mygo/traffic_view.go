package main

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
)

func rateText(rate float64) string { return formatBytes(uint64(max(0, rate))) + "/s" }

func (a *desktopApp) trafficDetail(c *ui.Context) {
	look := a.appearance()
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Padding(4, 24, 24, 24).Gap(16).Children(func() {
			ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
				label(c, "最近 90 秒", 13, muted(look))
				ui.Spacer(c)
				selection := valueOr(a.trafficPeer, "全部设备")
				options := append([]string{"全部设备"}, a.trafficPeers()...)
				if ui.Select(c, &selection, options).Width(190).Label("流量设备筛选").Changed() {
					a.trafficPeer = selection
					if selection == "全部设备" {
						a.trafficPeer = ""
					}
				}
			})
			stats, rate := historyStats(a.history, a.trafficPeer), a.latestRate()
			if a.trafficPeer != "" {
				rate = a.currentPeerRate(a.trafficPeer)
			}
			ui.Column(c).Grid().Columns(2).FillWidth().Gap(12).Children(func() {
				for _, item := range []struct {
					title                         string
					icon                          *ui.SVG
					current, average, peak, bytes float64
				}{
					{"下载", iconDown, rate.Received, stats.Average.Received, stats.Peak.Received, stats.Bytes.Received},
					{"上传", iconUp, rate.Sent, stats.Average.Sent, stats.Peak.Sent, stats.Bytes.Sent},
				} {
					ui.Column(c).FillWidth().Padding(16).Gap(8).Radius(10).Background(sheet(look)).Children(func() {
						kicker(c, item.title, look)
						trafficRate(c, item.icon, item.current, 27, look)
						average, peak, total := "—", "—", "—"
						if stats.Seconds > 0 {
							average, peak, total = rateText(item.average), rateText(item.peak), formatBytes(uint64(item.bytes))
						}
						label(c, "平均  "+average, 12, muted(look))
						label(c, "采样峰值  "+peak, 12, muted(look))
						label(c, "窗口传输量  "+total, 12, ink(look))
					})
				}
			})
			ui.Row(c).FillWidth().Gap(16).Children(func() {
				label(c, "↓ 下载", 12, pathColor(0, look))
				label(c, "↑ 上传", 12, pathColor(1, look))
				ui.Spacer(c)
				label(c, fmt.Sprintf("已采集 %.0f 秒", stats.Seconds), 11, muted(look))
			})
			a.drawTrafficChart(c, true, a.trafficPeer)
			label(c, "悬停查看时刻与速率 · 空白表示尚未采样", 11, muted(look))
			separator(c, look)
			kicker(c, "设备流量", look)
			peers := a.trafficPeers()
			if len(peers) == 0 {
				label(c, "连接设备后，这里会显示各设备的流量。", 13, muted(look))
			}
			for _, peer := range peers {
				peer := peer
				rate := a.currentPeerRate(peer)
				var sent, received uint64
				paths := []string{}
				for _, p := range a.snapshot.PeerTransports {
					if p.PeerID == peer {
						sent, received = sent+p.BytesSent, received+p.BytesReceived
						latency := "RTT 未测得"
						if p.RTTMS > 0 {
							latency = fmt.Sprintf("%d ms", p.RTTMS)
						}
						paths = append(paths, pathLabel(p.PathType)+" · "+latency+fmt.Sprintf(" · %d 条通道", p.ActiveChannels))
					}
				}
				row := ui.ButtonBase(c.Key("traffic-peer-" + peer)).Label("流量设备 " + peer).FillWidth().Padding(14).Radius(9).OnClick(func() { a.trafficPeer = peer })
				if a.trafficPeer == peer || row.Hovered() {
					row.Background(sheet(look))
				}
				row.Children(func() {
					ui.Column(c).FillWidth().Gap(7).Children(func() {
						ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
							ui.Icon(c, a.deviceIcon(peer, "")).Size(20, 20).TextColor(identityColor(peer, look))
							ui.Text(c, peer).Grow(1).MinWidth(0).FontSize(16).FontWeight(650).TextColor(ink(look)).SingleLine().Tooltip(peer)
							label(c, "↓ "+rateText(rate.Received), 12, pathColor(0, look))
							label(c, "↑ "+rateText(rate.Sent), 12, pathColor(1, look))
						})
						if len(paths) > 0 {
							label(c, strings.Join(paths, " / "), 11, muted(look))
							label(c, "当前连接累计 ↓ "+formatBytes(received)+" · ↑ "+formatBytes(sent), 11, muted(look))
						} else {
							label(c, "已断开 · 可查看保留的历史流量", 11, muted(look))
						}
					})
				})
			}
			separator(c, look)
			label(c, fmt.Sprintf("TCP %d 条会话 · UDP %d 条会话", tcpSessions(a.snapshot), udpSessions(a.snapshot)), 12, ink(look))
			label(c, "当前连接累计 ↓ "+formatBytes(sumReceived(a.snapshot))+" · ↑ "+formatBytes(sumSent(a.snapshot)), 12, muted(look))
			label(c, "累计按当前连接统计，重建连接后重新计数。", 11, muted(look))
		})
	})
}

func (a *desktopApp) drawTrafficChart(c *ui.Context, expanded bool, peer string) {
	count, height := 30, float32(82)
	if expanded {
		count, height = 90, 220
	}
	buckets := trafficBuckets(a.history, count, peer)
	peak := float64(1024)
	for _, b := range buckets {
		peak = max(peak, b.Rate.Sent, b.Rate.Received)
	}
	scale := a.trafficScale(fmt.Sprintf("%t/%s", expanded, peer), peak)
	look := a.appearance()
	chart := ui.Box(c).FillWidth().Height(height).Shrink(0).Label("流量历史图")
	mx, my, over := chart.PointerPosition()
	chart.Draw(func(p *ui.Painter, r ui.Rect) {
		plot := ui.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: r.H - 4}
		if expanded {
			plot = ui.Rect{X: r.X + 68, Y: r.Y + 12, W: max(1, r.W-70), H: r.H - 40}
			for i := 0; i <= 4; i++ {
				y := plot.Y + plot.H*float32(i)/4
				p.Fill(ui.Rect{X: plot.X, Y: y, W: plot.W, H: 1}, hair(look).Alpha(.6), 0)
				p.Text(r.X, y-6, rateText(scale*float64(4-i)/4), 10, muted(look))
			}
			if len(a.history) > 0 {
				p.Text(plot.X, plot.Y+plot.H+10, buckets[0].Start.Format("15:04:05"), 10, muted(look))
				p.Text(plot.X+plot.W/2-24, plot.Y+plot.H+10, buckets[count/2].Start.Format("15:04:05"), 10, muted(look))
				p.Text(plot.X+plot.W-48, plot.Y+plot.H+10, buckets[count-1].End.Format("15:04:05"), 10, muted(look))
			}
		}
		width := plot.W / float32(count)
		for i, bucket := range buckets {
			if bucket.Seconds == 0 {
				continue
			}
			x := plot.X + float32(i)*width
			bar := max(.5, (width-2)/2)
			up, down := float32(bucket.Rate.Sent/scale)*plot.H, float32(bucket.Rate.Received/scale)*plot.H
			p.Fill(ui.Rect{X: x, Y: plot.Y + plot.H - down, W: bar, H: max(1, down)}, pathColor(0, look), 0)
			p.Fill(ui.Rect{X: x + bar + 1, Y: plot.Y + plot.H - up, W: bar, H: max(1, up)}, pathColor(1, look), 0)
		}
		if expanded && len(a.history) == 0 {
			p.Text(plot.X+14, plot.Y+plot.H/2, "等待流量采样", 14, muted(look))
		}
		if !expanded || !over || mx < plot.X-r.X || my < plot.Y-r.Y || my > plot.Y-r.Y+plot.H {
			return
		}
		index := min(count-1, max(0, int((mx-(plot.X-r.X))/width)))
		bucket := buckets[index]
		x := plot.X + (float32(index)+.5)*width
		p.Fill(ui.Rect{X: x, Y: plot.Y, W: 1, H: plot.H}, ink(look).Alpha(.5), 0)
		boxWidth := min(float32(268), r.W-8)
		boxX := max(r.X+4, min(r.X+r.W-boxWidth-4, x-boxWidth/2))
		box := ui.Rect{X: boxX, Y: r.Y + 3, W: boxWidth, H: 84}
		p.Fill(box, paper(look), 8)
		p.Text(box.X+12, box.Y+10, bucket.Start.Format("15:04:05")+" – "+bucket.End.Format("15:04:05"), 12, ink(look))
		if bucket.Seconds == 0 {
			p.Text(box.X+12, box.Y+36, "尚未采样", 12, muted(look))
		} else {
			p.Text(box.X+12, box.Y+34, "↓ "+rateText(bucket.Rate.Received)+"   ↑ "+rateText(bucket.Rate.Sent), 12, ink(look))
			p.Text(box.X+12, box.Y+57, "合计 "+rateText(bucket.Rate.Sent+bucket.Rate.Received), 11, muted(look))
		}
	})
}
