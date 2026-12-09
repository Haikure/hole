pragma Singleton

import QtQuick 2.12

// Single source of truth for the plugin palette and metrics. Components must
// not hardcode colours; they read them from here.
QtObject {
    // Keep plugin text consistent with the requested host UI font. Qt falls
    // back to the nearest installed font when the device does not provide it.
    readonly property string fontFamily: "Microsoft YaHei"

    // Palette
    // Keep the plugin visually aligned with YInputPage/YColors instead of
    // introducing a second blue-black palette for the same host application.
    readonly property color background: "#0b0e12"
    readonly property color surface: "#171c23"
    readonly property color surfaceRaised: "#232b35"
    readonly property color accentSoft: "#16324d"
    readonly property color surfaceError: "#3a161c"
    readonly property color field: "#1e252e"
    readonly property color fieldActive: "#24405e"
    readonly property color border: "#2c3642"
    readonly property color borderHeader: "#3d4855"
    readonly property color borderActive: "#4aa3ff"

    readonly property color textPrimary: "#f5f7fa"
    readonly property color textSecondary: "#cdd3db"
    readonly property color textMuted: "#9aa3ae"
    readonly property color textPlaceholder: "#7a838e"
    readonly property color textFooter: "#7a838e"

    readonly property color accent: "#5eb0ff"
    readonly property color accentInk: "#06213a"
    readonly property color warning: "#f2a93b"
    readonly property color error: "#ff5a6a"
    readonly property color natGreen: "#6fdc9c"
    readonly property color natBlue: "#8cc4ff"
    readonly property color natYellow: "#f4d06f"
    readonly property color natRed: "#ff9c94"
    function natInk(tone) {
        return tone === "green" ? natGreen : tone === "blue" ? natBlue : tone === "yellow" ? natYellow : tone === "red" ? natRed : textSecondary
    }
    function natSurface(tone) {
        return tone === "green" ? "#143626" : tone === "blue" ? "#16324d" : tone === "yellow" ? "#3a3016" : tone === "red" ? "#42201f" : surface
    }

    readonly property color trackOff: "#3d4855"
    readonly property color trackOffBorder: "#55606d"
    readonly property color knobOff: "#dfe3e8"
    readonly property color statusIdle: "#55606d"

    // Metrics
    readonly property int pageMargin: 8
    readonly property int contentWidth: 304
    readonly property int spacing: 6
    readonly property int cardPadding: 7
    readonly property int cardSpacing: 5
    readonly property int radius: 10
    readonly property int radiusCard: 10
    readonly property int radiusSmall: 6
    readonly property int radiusPill: 999
    readonly property int borderWidth: 1
    readonly property int controlHeight: 38
    readonly property int rowHeight: 36
    readonly property int tapMin: 40
    readonly property int actionHeight: 32

    // Type scale
    readonly property int fontHeader: 16
    readonly property int fontTitle: 13
    readonly property int fontValue: 12
    readonly property int fontLabel: 11
    readonly property int fontCaption: 10
    readonly property int fontMicro: 9
    readonly property int fontDisplay: 21
    readonly property string fontMono: "monospace"
}
