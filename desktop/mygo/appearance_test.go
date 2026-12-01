package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestAppearancePickerSwitchesWholePalette(t *testing.T) {
	a := &desktopApp{preview: true, reduceMotion: true, page: pageSettings, settingsTab: 2, configText: previewConfig(), snapshot: previewSnapshot()}
	view := ui.NewTester(a.view, 1100, 760)
	for _, preset := range colorPresets {
		if err := view.Click(preset.Name); err != nil {
			t.Fatal(err)
		}
		view.Advance(300 * time.Millisecond)
		if a.themeID != preset.ID || paper(a.appearance()) != preset.Light.Paper || accent(a.appearance()) != preset.Light.Accent {
			t.Fatal("palette selection did not change backgrounds and controls", preset.ID)
		}
	}
	a.dark = true
	view.Frame()
	if paper(a.appearance()) != presetForID(a.themeID).Dark.Paper {
		t.Fatal("dark mode lost the selected palette")
	}
	for _, id := range []string{"", "unknown-theme"} {
		a.themeID = id
		if a.appearance().preset.ID != "paper" || !a.appearance().dark {
			t.Fatal("old or unknown preference did not preserve dark mode with the default palette")
		}
	}
}

func TestTrafficBucketsPreserveWindowAndAverage(t *testing.T) {
	history := make([]trafficSample, 90)
	for i := range history {
		history[i] = trafficSample{Sent: float64(i + 1), Received: float64(2 * (i + 1))}
	}
	buckets := trafficBuckets(history, 30)
	if len(buckets) != 30 || buckets[0].Sent != 2 || buckets[29].Sent != 89 || buckets[29].Received != 178 {
		t.Fatal("chart shortened the window or changed rate units", buckets)
	}
	short := trafficBuckets([]trafficSample{{Sent: 120, Received: 240}}, 30)
	if short[0] != (trafficSample{}) || short[29].Sent != 120 || short[29].Received != 240 {
		t.Fatal("startup samples must align right without averaging missing time as zero", short)
	}
	history = append([]trafficSample{{Sent: 9000}}, history...)
	if trafficBuckets(history, 30)[0].Sent != 2 {
		t.Fatal("samples older than 90 seconds leaked into the chart")
	}
}
