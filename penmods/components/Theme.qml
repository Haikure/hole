pragma Singleton

import QtQuick 2.12

// Neutral surfaces and azure accents shared by every plugin page.
QtObject {
    readonly property string fontFamily: typeof qmlGlobal !== "undefined"
                                         ? qmlGlobal.fontFamily : "sans-serif"

    // Palette
    readonly property color background: "#0D0E14"
    readonly property color surface: "#1A1B21"
    readonly property color surfaceRaised: "#23242C"
    readonly property color accentSoft: "#25303C"
    readonly property color surfaceError: "#35252B"
    readonly property color field: "#23242C"
    readonly property color fieldActive: "#25303C"
    readonly property color border: "#2C2D34"
    readonly property color borderHeader: "#3B3D46"
    readonly property color borderActive: "#335C84"
    readonly property color overlay: "#B30D0E14"

    readonly property color textPrimary: "#EBECF2"
    readonly property color textSecondary: "#D2D4DC"
    readonly property color textMuted: "#90929A"
    readonly property color textPlaceholder: "#858791"
    readonly property color textFooter: "#90929A"

    readonly property color accent: "#3676B3"
    readonly property color accentText: "#8BB0D6"
    readonly property color accentInk: "#FFFFFF"
    readonly property color warning: "#D7B67C"
    readonly property color error: "#D99AA2"
    readonly property color natGreen: "#88B9A0"
    readonly property color natBlue: "#8BB0D6"
    readonly property color natYellow: "#D7B67C"
    readonly property color natRed: "#D99AA2"
    function natInk(tone) {
        return tone === "green" ? natGreen : tone === "blue" ? natBlue : tone === "yellow" ? natYellow : tone === "red" ? natRed : textSecondary
    }
    function natSurface(tone) {
        return tone === "green" ? "#25342E" : tone === "blue" ? accentSoft : tone === "yellow" ? "#363126" : tone === "red" ? surfaceError : surface
    }

    readonly property color trackOff: "#35363F"
    readonly property color trackOffBorder: "#484A55"
    readonly property color knobOff: "#D2D4DC"
    readonly property color statusIdle: "#636570"

    // Metrics
    readonly property int pageMargin: 10
    readonly property int contentLeft: 48
    readonly property int contentWidth: 304
    readonly property int spacing: 6
    readonly property int cardPadding: 7
    readonly property int cardSpacing: 5
    readonly property int radius: 8
    readonly property int radiusCard: 12
    readonly property int radiusSmall: 7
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
