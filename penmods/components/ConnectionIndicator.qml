import QtQuick 2.12
import "."

Item {
    id: indicator
    property bool requested: false
    property bool connected: false
    readonly property string phase: connected ? "connected" : requested ? "connecting" : "idle"
    readonly property bool spinning: visible && phase === "connecting"
    readonly property real minimumSweep: 10
    readonly property real maximumSweep: 270
    property real sweep: minimumSweep
    property real baseAngle: -90
    property real tailAdvance: 0
    implicitWidth: 32
    implicitHeight: 32

    onSpinningChanged: if (spinning) {
        sweep = minimumSweep
        baseAngle = -90
        tailAdvance = 0
    }
    onSweepChanged: arc.requestPaint()
    onBaseAngleChanged: arc.requestPaint()
    onTailAdvanceChanged: arc.requestPaint()

    Rectangle {
        anchors.fill: parent
        radius: Math.min(width, height) / 2
        color: indicator.phase === "connected" ? Theme.natGreen
             : indicator.phase === "connecting" ? Theme.natYellow : Theme.statusIdle
        Behavior on color { ColorAnimation { duration: 260; easing.type: Easing.InOutCubic } }
    }
    NATIcon {
        anchors.centerIn: parent
        width: 28; height: 28
        name: "close"; tint: Theme.textPrimary
        opacity: indicator.phase === "idle" ? 1 : 0
        visible: opacity > 0
        scale: indicator.phase === "idle" ? 1 : 0.85
        Behavior on opacity { NumberAnimation { duration: 140 } }
        Behavior on scale { NumberAnimation { duration: 220; easing.type: Easing.OutCubic } }
    }
    Canvas {
        id: arc
        anchors.fill: parent
        antialiasing: true
        opacity: indicator.phase === "connecting" ? 1 : 0
        visible: opacity > 0
        scale: indicator.phase === "connecting" ? 1 : 0.9
        Behavior on opacity { NumberAnimation { duration: 180 } }
        Behavior on scale { NumberAnimation { duration: 220; easing.type: Easing.OutCubic } }
        onWidthChanged: requestPaint()
        onHeightChanged: requestPaint()
        onVisibleChanged: if (visible) requestPaint()
        onPaint: {
            var c = getContext("2d"), side = Math.min(width, height)
            c.clearRect(0, 0, width, height)
            c.lineWidth = side / 16
            c.lineCap = "round"
            c.strokeStyle = Theme.background
            var start = (indicator.baseAngle + indicator.tailAdvance) * Math.PI / 180
            c.beginPath()
            c.arc(width / 2, height / 2, side * 0.375, start, start + indicator.sweep * Math.PI / 180)
            c.stroke()
        }
        NumberAnimation on rotation {
            from: 0; to: 360; duration: 1568
            easing.type: Easing.Linear
            loops: Animation.Infinite
            running: indicator.spinning
        }
    }
    SequentialAnimation {
        running: indicator.spinning
        loops: Animation.Infinite
        NumberAnimation {
            target: indicator; property: "sweep"
            from: indicator.minimumSweep; to: indicator.maximumSweep
            duration: 667; easing.type: Easing.Bezier
            easing.bezierCurve: [0.4, 0, 0.2, 1, 1, 1]
        }
        ParallelAnimation {
            NumberAnimation {
                target: indicator; property: "sweep"
                from: indicator.maximumSweep; to: indicator.minimumSweep
                duration: 667; easing.type: Easing.Bezier
                easing.bezierCurve: [0.4, 0, 0.2, 1, 1, 1]
            }
            NumberAnimation {
                target: indicator; property: "tailAdvance"
                from: 0; to: indicator.maximumSweep - indicator.minimumSweep
                duration: 667; easing.type: Easing.Bezier
                easing.bezierCurve: [0.4, 0, 0.2, 1, 1, 1]
            }
        }
        ScriptAction {
            script: {
                indicator.baseAngle = (indicator.baseAngle + indicator.maximumSweep - indicator.minimumSweep) % 360
                indicator.tailAdvance = 0
            }
        }
    }
    Canvas {
        id: check
        anchors.fill: parent
        antialiasing: true
        property real progress: indicator.phase === "connected" ? 1 : 0
        opacity: indicator.phase === "connected" ? 1 : 0
        visible: opacity > 0
        scale: indicator.phase === "connected" ? 1 : 0.85
        Behavior on opacity { NumberAnimation { duration: 160 } }
        Behavior on scale { NumberAnimation { duration: 280; easing.type: Easing.OutCubic } }
        Behavior on progress {
            SequentialAnimation {
                PauseAnimation { duration: indicator.phase === "connected" ? 70 : 0 }
                NumberAnimation { duration: 280; easing.type: Easing.OutCubic }
            }
        }
        onProgressChanged: requestPaint()
        onWidthChanged: requestPaint()
        onHeightChanged: requestPaint()
        onVisibleChanged: if (visible) requestPaint()
        onPaint: {
            var c = getContext("2d"), side = Math.min(width, height)
            c.clearRect(0, 0, width, height)
            if (progress <= 0) return
            c.save()
            c.translate((width - side) / 2, (height - side) / 2)
            c.scale(side / 32, side / 32)
            c.strokeStyle = Theme.background
            c.lineWidth = 2; c.lineCap = "round"; c.lineJoin = "round"
            var ax = 9, ay = 16, bx = 13.5, by = 20.5, cx = 23, cy = 11
            var first = Math.sqrt(40.5), last = Math.sqrt(180.5)
            var distance = progress * (first + last)
            c.beginPath(); c.moveTo(ax, ay)
            if (distance <= first) {
                var t = distance / first
                c.lineTo(ax + (bx - ax) * t, ay + (by - ay) * t)
            } else {
                c.lineTo(bx, by)
                var u = Math.min(1, (distance - first) / last)
                c.lineTo(bx + (cx - bx) * u, by + (cy - by) * u)
            }
            c.stroke()
            c.restore()
        }
    }
    Accessible.role: Accessible.StaticText
    Accessible.name: phase === "connected" ? "连接成功" : phase === "connecting" ? "正在连接" : "尚未连接"
}
