package main

import (
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
)

// Render actual UI frames, including control clicks and MyGo's transitions.
// This is the same view as the native window, with explicitly labelled sample data.
func renderAnimation(a *desktopApp, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	diagramOnly := a.boardFocus == "map"
	if !diagramOnly {
		a.page, a.boardFocus = pageHome, ""
		a.metricPeerID, a.metricTransportID = "", ""
	}
	tester := ui.NewTester(a.view, 1100, 760)
	palette := previewPalette(a.dark)
	lookup := make([]uint8, 32768)
	for i := range lookup {
		r, g, b := uint8((i>>10)&31)*8+4, uint8((i>>5)&31)*8+4, uint8(i&31)*8+4
		lookup[i] = uint8(palette.Index(color.RGBA{R: r, G: g, B: b, A: 255}))
	}
	animation := &gif.GIF{LoopCount: 0}
	actions := map[int]string{4: "设备节点 studio-laptop", 10: "本机节点", 14: "设备连接", 32: "收起面板", 40: "房间语音", 58: "收起面板", 66: "服务", 74: "添加服务"}
	frames, delay := 88, 8
	if diagramOnly {
		actions, frames, delay = nil, 140, 5
	}
	for frame := 0; frame < frames; frame++ {
		if diagramOnly {
			node := map[int]string{32: "设备节点 studio-laptop", 72: "设备节点 home-nas"}[frame]
			if node != "" {
				if bounds, ok := tester.Find(node); ok {
					tester.Move(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
				}
			} else if frame == 112 {
				tester.Move(1080, 20)
			}
		}
		if name, ok := actions[frame]; ok {
			if err := tester.Click(name); err != nil {
				return fmt.Errorf("动效预览 %s: %w", name, err)
			}
		}
		tester.Advance(time.Duration(delay) * 10 * time.Millisecond)
		source := tester.Image()
		out := image.NewPaletted(source.Bounds(), palette)
		for y := 0; y < source.Bounds().Dy(); y++ {
			for x := 0; x < source.Bounds().Dx(); x++ {
				i := y*source.Stride + x*4
				index := int(source.Pix[i]>>3)<<10 | int(source.Pix[i+1]>>3)<<5 | int(source.Pix[i+2]>>3)
				out.Pix[y*out.Stride+x] = lookup[index]
			}
		}
		animation.Image = append(animation.Image, out)
		animation.Delay = append(animation.Delay, delay)
	}
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return gif.EncodeAll(file, animation)
}

func previewPalette(dark bool) color.Palette {
	var palette color.Palette
	base := []ui.Color{ink(dark), muted(dark), sheet(dark), hair(dark), accent(dark), pathColor(0), pathColor(1), pathColor(2), pathColor(3), ui.Hex("#82917A")}
	base = append(base, paper(dark), ui.Hex("#FFFFFF"))
	for _, c := range base {
		for _, fraction := range []float32{0, .13, .26, .39, .52, .65, .78, .89, .96} {
			mixed := c.Mix(paper(dark), fraction)
			palette = append(palette, color.NRGBA{R: mixed.R, G: mixed.G, B: mixed.B, A: 255})
		}
	}
	return palette
}
