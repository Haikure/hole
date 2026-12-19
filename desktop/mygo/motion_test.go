package main

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Check the rendered first frame, not just the final UI state: replacing the
// children immediately can look correct at rest while still flashing on click.
func TestDesktopContentTransitions(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		focus         string
		page          int
	}{
		{"board", 1100, 760, "devices", pageHome},
		{"small_board", 900, 620, "devices", pageHome},
		{"page", 1100, 760, "", pageServices},
		{"settings", 1100, 760, "", pageSettings},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &desktopApp{preview: true, configText: previewConfig(), snapshot: previewSnapshot()}
			if tc.name == "settings" {
				a.page = pageSettings
			}
			view := ui.NewTester(a.view, tc.width, tc.height)
			view.Advance(time.Second)
			before := cloneFrame(view.Image())
			region := image.Rect(0, 64, tc.width, tc.height)
			if tc.name == "settings" {
				heading, ok := view.Find("信令与房间")
				if !ok {
					t.Fatal("missing connection settings")
				}
				region.Min.Y = int(heading.Y)
				a.switchSettingsTab(1)
			}
			a.boardFocus, a.page = tc.focus, tc.page
			view.Frame()
			if changed := changedPixels(before, view.Image(), region); changed > .005 {
				t.Fatalf("content replaced before sliding: %.2f%% of pixels changed", changed*100)
			}
			view.Advance(120 * time.Millisecond)
			middle := cloneFrame(view.Image())
			if changedPixels(before, middle, region) < .005 {
				t.Fatal("transition did not move between frames")
			}
			view.Advance(600 * time.Millisecond)
			if changedPixels(middle, view.Image(), region) < .001 {
				t.Fatal("transition jumped to its final content")
			}
			// Collapse/return must preserve the outgoing content too.
			before = cloneFrame(view.Image())
			a.boardFocus, a.page = "", pageHome
			if tc.name == "settings" {
				a.page = pageSettings
				a.switchSettingsTab(0)
			}
			view.Frame()
			if changed := changedPixels(before, view.Image(), region); changed > .005 {
				t.Fatalf("return replaced content before sliding: %.2f%%", changed*100)
			}
			view.Advance(600 * time.Millisecond)
			if tc.name == "settings" {
				if !view.HasText("信令与房间") {
					t.Fatal("return did not restore connection settings")
				}
			} else if !view.HasText("本机实时带宽") {
				t.Fatal("return did not restore the board")
			}
		})
	}
}

func TestDesktopTransitionCanReverseAndReduceMotion(t *testing.T) {
	a := &desktopApp{preview: true, configText: previewConfig(), snapshot: previewSnapshot()}
	view := ui.NewTester(a.view, 1100, 760)
	for _, focus := range []string{"devices", "", "voice", "hero", ""} {
		a.boardFocus = focus
		view.Frame()
		view.Advance(70 * time.Millisecond)
	}
	view.Advance(time.Second)
	if err := view.Click("当前设备"); err != nil {
		t.Fatal("a leaving view intercepted input:", err)
	}
	view.Advance(time.Second)
	if !view.HasText("公网 IP · 2001:db8::20") || !view.HasText("内网 IP · 192.168.1.20") {
		t.Fatal("device details lost the active IPs")
	}
	a.reduceMotion = true
	a.page = pageServices
	view.Frame()
	if err := view.Click("添加服务"); err != nil {
		t.Fatal("reduced motion left the destination invisible or blocked:", err)
	}
}

func TestBoardContentVisibleThroughResize(t *testing.T) {
	a := &desktopApp{preview: true, configText: previewConfig(), snapshot: previewSnapshot()}
	view := ui.NewTesterWith(a.view, 1260, 850, ui.TesterOptions{Now: time.Unix(1_800_000_000, 0)})
	view.Advance(time.Second)
	for _, step := range []struct{ click, panel string }{
		{"设备连接", "设备连接"},
		{"房间语音", "房间语音"},
		{"收起面板", "房间语音"},
	} {
		if err := view.Click(step.click); err != nil {
			t.Fatal(err)
		}
		// Sample the whole resize, including the handoff between the old
		// and new content that first/final-frame checks cannot see.
		for elapsed := time.Duration(0); elapsed <= 600*time.Millisecond; elapsed += 16 * time.Millisecond {
			r, ok := view.Find(step.panel)
			if !ok {
				t.Fatal("missing panel:", step.panel)
			}
			region := image.Rect(int(r.X)+4, int(r.Y)+4, int(r.X+r.W)-4, int(r.Y+r.H)-4)
			if pixels := contentPixels(view.Image(), region, paper(a.appearance())); pixels < 40 {
				t.Fatalf("%s left the panel blank after %v: %d content pixels", step.click, elapsed, pixels)
			}
			view.Advance(16 * time.Millisecond)
		}
	}
}

func contentPixels(frame *image.RGBA, region image.Rectangle, background ui.Color) int {
	pixels := 0
	region = region.Intersect(frame.Bounds())
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			pixel := frame.RGBAAt(x, y)
			if absDelta(pixel.R, background.R) > 48 || absDelta(pixel.G, background.G) > 48 || absDelta(pixel.B, background.B) > 48 {
				pixels++
			}
		}
	}
	return pixels
}

func cloneFrame(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func changedPixels(a, b *image.RGBA, r image.Rectangle) float64 {
	changed := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			left, right := a.RGBAAt(x, y), b.RGBAAt(x, y)
			// Exit layers rasterize fractional text edges differently. Count
			// displaced content, not the small antialiasing differences.
			if absDelta(left.R, right.R) > 96 || absDelta(left.G, right.G) > 96 || absDelta(left.B, right.B) > 96 {
				changed++
			}
		}
	}
	return float64(changed) / float64(r.Dx()*r.Dy())
}

func absDelta(a, b uint8) int { return max(int(a)-int(b), int(b)-int(a)) }
