package main

import (
	"github.com/egoist/mygo/ui"
	"hole/core"
)

// Line icons use a 24-unit grid, round joins and the same stroke weight.
// They describe controls or device types; none are font glyph substitutes.
func lineIcon(shapes string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + shapes + `</svg>`))
}

var (
	iconSettings = lineIcon(`<path d="M9 4 10 2h4l1 2 2 1 2-.2 2 3.4-1.2 1.8v2l1.2 1.8-2 3.4-2-.2-2 1-1 2h-4l-1-2-2-1-2 .2-2-3.4L4.2 12v-2L3 8.2l2-3.4L7 5Z"/><circle cx="12" cy="11" r="3"/>`)
	iconMonitor  = lineIcon(`<rect x="3" y="4" width="18" height="12" rx="2"/><path d="M8 21h8m-4-5v5"/>`)
	iconServer   = lineIcon(`<rect x="4" y="3" width="16" height="7" rx="2"/><rect x="4" y="14" width="16" height="7" rx="2"/><path d="M8 6.5h.01M8 17.5h.01M12 6.5h5m-5 11h5"/>`)
	iconPhone    = lineIcon(`<rect x="6" y="2" width="12" height="20" rx="3"/><path d="M10 5h4m-2 14h.01"/>`)
	iconWatch    = lineIcon(`<rect x="6" y="6" width="12" height="12" rx="4"/><path d="m9 6 1-4h4l1 4m-6 12 1 4h4l1-4m-3-8v3l2 1"/>`)
	iconNetwork  = lineIcon(`<rect x="8" y="2" width="8" height="6" rx="1.5"/><rect x="2" y="16" width="7" height="6" rx="1.5"/><rect x="15" y="16" width="7" height="6" rx="1.5"/><path d="M12 8v4m-6.5 4v-4h13v4"/>`)
	iconMic      = lineIcon(`<rect x="9" y="2" width="6" height="13" rx="3"/><path d="M5 10v2a7 7 0 0 0 14 0v-2m-7 9v3m-4 0h8"/>`)
	iconMuted    = lineIcon(`<path d="M9 5V4a3 3 0 0 1 6 0v7m-6-2v3a3 3 0 0 0 5 2m-9-4v2a7 7 0 0 0 12 5m2-5v-2m-7 9v3m-4 0h8M3 3l18 18"/>`)
	iconPower    = lineIcon(`<path d="M12 2v10M6 5a9 9 0 1 0 12 0"/>`)
	iconRefresh  = lineIcon(`<path d="M20 8a8.5 8.5 0 0 0-15-3L2 8m0-6v6h6m-4 8a8.5 8.5 0 0 0 15 3l3-3m0 6v-6h-6"/>`)
	iconArrow    = lineIcon(`<path d="M4 12h16m-6-6 6 6-6 6"/>`)
	iconBack     = lineIcon(`<path d="M20 12H4m6-6-6 6 6 6"/>`)
	iconDown     = lineIcon(`<path d="M12 3v18m-6-6 6 6 6-6"/>`)
	iconUp       = lineIcon(`<path d="M12 21V3m-6 6 6-6 6 6"/>`)
	iconPlus     = lineIcon(`<path d="M12 4v16M4 12h16"/>`)
	iconClose    = lineIcon(`<path d="m5 5 14 14M19 5 5 19"/>`)
	iconCheck    = lineIcon(`<path d="m4 12 5 5L20 6"/>`)
	iconFolder   = lineIcon(`<path d="M3 7V5a2 2 0 0 1 2-2h5l3 3h6a2 2 0 0 1 2 2v11a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7Z"/>`)
	iconSave     = lineIcon(`<path d="M4 3h13l4 4v14H3V3Zm3 0v7h10V3M7 21v-7h10v7"/>`)
	iconEdit     = lineIcon(`<path d="m15 4 5 5M4 15 16 3a2 2 0 0 1 5 5L9 20l-6 1Z"/>`)
	iconTrash    = lineIcon(`<path d="M3 6h18M9 6V3h6v3m-10 0 1 15h12l1-15m-9 4v7m4-7v7"/>`)
	iconFile     = lineIcon(`<path d="M14 2H5v20h14V7Zm0 0v6h5M8 12h8m-8 4h8"/>`)
	iconSearch   = lineIcon(`<circle cx="10.5" cy="10.5" r="7.5"/><path d="m16 16 5 5"/>`)
	iconMoon     = lineIcon(`<path d="M20 15A9 9 0 0 1 9 4a9 9 0 1 0 11 11Z"/>`)
	iconNAT      = lineIcon(`<path d="M3 9a14 14 0 0 1 18 0M6 12a9 9 0 0 1 12 0m-9 3a5 5 0 0 1 6 0"/><circle cx="12" cy="19" r="1"/>`)
	iconMapping  = lineIcon(`<path d="M3 7h17m-4-4 4 4-4 4M21 17H4m4-4-4 4 4 4"/>`)
	iconShield   = lineIcon(`<path d="m12 2 8 3v6c0 5-4 8-8 11-4-3-8-6-8-11V5Z"/><path d="m8 12 3 3 5-6"/>`)
	iconTrend    = lineIcon(`<path d="M3 3v18h18M6 15l5-5 4 3 6-8m-5 0h5v5"/>`)
	iconSteps    = lineIcon(`<path d="M3 19h6v-6h6V7h6M4 4h.01m5 0h.01m5 0h.01"/>`)
)

var iconMinecraft = lineIcon(`<g stroke="none"><path fill="#95643f" d="m2 7 10 5v10L2 17Z"/><path fill="#69462f" d="m12 12 10-5v10l-10 5Z"/><path fill="#7cbb48" d="m12 2 10 5-10 5L2 7Z"/><path fill="#579936" d="m2 7 10 5v4l-3-1.5v-2l-3-1.5v2l-4-2Z"/><path fill="#3d752b" d="m12 12 10-5v4l-3 1.5v-1l-3 1.5v2l-4 2Z"/><path fill="#a1d565" d="m8 4 3 1.5-3 1.5L5 5.5Zm6 3 3 1.5-3 1.5L11 8.5Z"/><path fill="#754c32" d="m4 13 2 1v2l-2-1Zm5 4 2 1v2l-2-1Z"/><path fill="#95643f" d="m14 17 2-1v2l-2 1Zm5-3 2-1v2l-2 1Z"/></g>`)

func platformIcon(platform core.DevicePlatform) *ui.SVG {
	switch platform {
	case core.DevicePlatformCLI:
		return iconServer
	case core.DevicePlatformDesktop:
		return iconMonitor
	case core.DevicePlatformMinecraft:
		return iconMinecraft
	case core.DevicePlatformPhone:
		return iconPhone
	case core.DevicePlatformWear:
		return iconWatch
	default:
		return iconNetwork
	}
}

func (a *desktopApp) deviceIcon(device string, platform core.DevicePlatform) *ui.SVG {
	if !platform.Valid() && a.snapshot.Room != nil {
		for _, member := range a.snapshot.Room.Members {
			if member.DeviceName == device && member.Platform.Valid() {
				return platformIcon(member.Platform)
			}
		}
	}
	if !platform.Valid() {
		for _, peer := range a.snapshot.PeerTransports {
			if peer.PeerID == device && peer.Platform.Valid() {
				return platformIcon(peer.Platform)
			}
		}
	}
	return platformIcon(platform)
}
