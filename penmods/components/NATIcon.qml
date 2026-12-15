import QtQuick 2.12
import "."

Canvas {
    id: icon
    property string name: "network"
    property color tint: Theme.accentText
    implicitWidth: 20; implicitHeight: 20
    antialiasing: true
    onNameChanged: requestPaint()
    onTintChanged: requestPaint()
    onWidthChanged: requestPaint()
    onHeightChanged: requestPaint()
    onVisibleChanged: if (visible) requestPaint()
    onPaint: {
        var c = getContext("2d")
        c.clearRect(0, 0, width, height)
        c.save()
        var factor = Math.min(width, height) / 24
        c.translate((width - 24 * factor) / 2, (height - 24 * factor) / 2)
        c.scale(factor, factor)
        c.strokeStyle = tint; c.fillStyle = tint
        c.lineWidth = 1.6; c.lineCap = "round"; c.lineJoin = "round"
        var filled = false
        function roundedBox(x, y, w, h, r) {
            c.moveTo(x + r, y); c.lineTo(x + w - r, y)
            c.quadraticCurveTo(x + w, y, x + w, y + r)
            c.lineTo(x + w, y + h - r); c.quadraticCurveTo(x + w, y + h, x + w - r, y + h)
            c.lineTo(x + r, y + h); c.quadraticCurveTo(x, y + h, x, y + h - r)
            c.lineTo(x, y + r); c.quadraticCurveTo(x, y, x + r, y)
            c.closePath()
        }
        function arrowHead(x, y, size, angle) {
            c.save(); c.translate(x, y); c.rotate(angle)
            c.moveTo(-size, -size)
            c.lineTo(-0.6, -0.6)
            c.quadraticCurveTo(0, 0, -0.6, 0.6)
            c.lineTo(-size, size)
            c.restore()
        }
        // One filled outline joins the shaft and head without overlapping strokes.
        function arrow(x, y, length, head, angle) {
            var r = c.lineWidth / 2, d = r / Math.sqrt(2)
            var join = 2 * d + r, tail = -length
            c.save(); c.translate(x, y); c.rotate(angle)
            c.moveTo(tail, -r)
            c.bezierCurveTo(tail + 4, -r - 0.2, -6, -r - 0.2, -join, -r)
            c.lineTo(-head - d, -head + d)
            c.arc(-head, -head, r, Math.PI * 3 / 4, Math.PI * 7 / 4)
            c.lineTo(d, -d); c.arc(0, 0, r, -Math.PI / 4, Math.PI / 4)
            c.lineTo(-head + d, head + d)
            c.arc(-head, head, r, Math.PI / 4, Math.PI * 5 / 4)
            c.lineTo(-join, r)
            c.bezierCurveTo(-6, r - 0.2, tail + 4, r - 0.2, tail, r)
            c.arc(tail, 0, r, Math.PI / 2, Math.PI * 3 / 2); c.closePath()
            c.restore()
        }
        // A single contour also keeps the centre of plus/close at the same weight.
        function cross(reach) {
            var r = c.lineWidth / 2
            c.moveTo(12 + r, 12 - reach)
            c.arc(12, 12 - reach, r, 0, Math.PI, true)
            c.lineTo(12 - r, 12 - r); c.lineTo(12 - reach, 12 - r)
            c.arc(12 - reach, 12, r, -Math.PI / 2, Math.PI / 2, true)
            c.lineTo(12 - r, 12 + r); c.lineTo(12 - r, 12 + reach)
            c.arc(12, 12 + reach, r, Math.PI, 0, true)
            c.lineTo(12 + r, 12 + r); c.lineTo(12 + reach, 12 + r)
            c.arc(12 + reach, 12, r, Math.PI / 2, -Math.PI / 2, true)
            c.lineTo(12 + r, 12 - r); c.closePath()
        }
        c.beginPath()
        if (name === "back") {
            arrowHead(9, 12, 5.5, Math.PI)
        } else if (name === "grip") {
            for (var row = 6; row <= 18; row += 6) {
                c.moveTo(10, row); c.arc(9, row, 1, 0, Math.PI * 2)
                c.moveTo(16, row); c.arc(15, row, 1, 0, Math.PI * 2)
            }
            c.fill()
        } else if (name === "warning") {
            c.moveTo(10.6, 4.3); c.quadraticCurveTo(12, 2, 13.4, 4.3)
            c.lineTo(21, 17.5); c.quadraticCurveTo(22.5, 20, 19.5, 20)
            c.lineTo(4.5, 20); c.quadraticCurveTo(1.5, 20, 3, 17.5); c.closePath()
            c.moveTo(12, 8.5); c.lineTo(12, 12.5)
            c.moveTo(12, 16); c.lineTo(12, 16.1)
        } else if (name === "edit") {
            c.moveTo(5, 14.6); c.lineTo(15.1, 4.6)
            c.quadraticCurveTo(16.1, 3.6, 17.2, 4.6); c.lineTo(19.4, 6.8)
            c.quadraticCurveTo(20.4, 7.9, 19.4, 8.9); c.lineTo(9.3, 19)
            c.quadraticCurveTo(8.9, 19.5, 8.2, 19.6); c.lineTo(4.5, 20)
            c.quadraticCurveTo(3.9, 20.1, 4, 19.4); c.lineTo(4.5, 15.7)
            c.quadraticCurveTo(4.6, 15, 5, 14.6); c.closePath()
            c.moveTo(13.9, 5.8); c.lineTo(18.2, 10.1)
            c.moveTo(5.2, 14.9); c.quadraticCurveTo(7.6, 15.6, 9.1, 18.8)
        } else if (name === "power") {
            c.moveTo(12, 3); c.lineTo(12, 10.5)
            c.moveTo(12 + 8.5 / Math.sqrt(2), 12 - 8.5 / Math.sqrt(2))
            c.arc(12, 12, 8.5, -Math.PI / 4, Math.PI * 1.25)
        } else if (name === "core") {
            roundedBox(6, 6, 12, 12, 3); roundedBox(9.5, 9.5, 5, 5, 1.3)
            for (var pin = 8; pin <= 16; pin += 4) {
                c.moveTo(pin, 3); c.lineTo(pin, 6); c.moveTo(pin, 18); c.lineTo(pin, 21)
                c.moveTo(3, pin); c.lineTo(6, pin); c.moveTo(18, pin); c.lineTo(21, pin)
            }
        } else if (name === "settings") {
            var knobs = [8, 16, 10]
            for (var knob = 0; knob < knobs.length; ++knob) {
                var sx = knobs[knob], sy = 6 + knob * 6
                c.moveTo(3, sy); c.quadraticCurveTo((sx + 3) / 2, sy - 0.3, sx - 3, sy)
                c.moveTo(sx + 3, sy); c.quadraticCurveTo((sx + 21) / 2, sy + 0.3, 21, sy)
                c.moveTo(sx + 2.3, sy); c.arc(sx, sy, 2.3, 0, Math.PI * 2)
            }
        } else if (name === "device") {
            roundedBox(3, 4, 18, 12, 2.7)
            c.moveTo(12, 16); c.lineTo(12, 20.3)
            c.moveTo(8, 21); c.quadraticCurveTo(12, 19.6, 16, 21)
        } else if (name === "chevron") {
            arrowHead(15, 12, 5.5, 0)
        } else if (name === "plus") {
            cross(7); filled = true
        } else if (name === "close") {
            c.translate(12, 12); c.rotate(Math.PI / 4); c.translate(-12, -12)
            cross(8.5); filled = true
        } else if (name === "refresh") {
            var arcEnd = 5.5
            c.arc(12, 12, 8, 0.45, arcEnd - 0.15)
            arrowHead(12 + 8 * Math.cos(arcEnd), 12 + 8 * Math.sin(arcEnd), 4, arcEnd + Math.PI / 2)
        } else if (name === "play") {
            c.moveTo(7, 6); c.quadraticCurveTo(7, 3.5, 9.2, 4.8)
            c.lineTo(18.7, 10.5); c.quadraticCurveTo(21, 12, 18.7, 13.5)
            c.lineTo(9.2, 19.2); c.quadraticCurveTo(7, 20.5, 7, 18); c.closePath()
        } else if (name === "pause") {
            roundedBox(6, 4, 4, 16, 1.8); roundedBox(14, 4, 4, 16, 1.8)
        } else if (name === "previous" || name === "next") {
            if (name === "next") { c.translate(24, 0); c.scale(-1, 1) }
            c.moveTo(6, 5); c.lineTo(6, 19); arrowHead(10, 12, 6, Math.PI)
        } else if (name === "check") {
            c.moveTo(4.5, 12.2); c.lineTo(8.2, 15.9)
            c.quadraticCurveTo(9, 16.8, 9.9, 15.8); c.lineTo(20, 6)
        } else if (name === "upload" || name === "download") {
            arrow(12, name === "download" ? 20 : 4, 16, 5.5, name === "download" ? Math.PI / 2 : -Math.PI / 2)
            filled = true
        } else if (name === "latency") {
            c.arc(12, 12, 9, 0, Math.PI * 2)
            c.moveTo(12, 6); c.lineTo(12, 11.2); c.quadraticCurveTo(12, 12.2, 12.9, 12.7); c.lineTo(16, 14)
        } else if (name === "activity") {
            c.moveTo(2, 12); c.lineTo(5, 12); c.quadraticCurveTo(6, 12, 6.5, 10.5)
            c.lineTo(8.2, 5.6); c.quadraticCurveTo(9, 3.4, 9.8, 5.7)
            c.lineTo(13.2, 18.4); c.quadraticCurveTo(14, 20.7, 14.8, 18.4)
            c.lineTo(16.5, 13.5); c.quadraticCurveTo(17, 12, 18, 12); c.lineTo(22, 12)
        } else if (name === "trash") {
            c.moveTo(4, 7); c.quadraticCurveTo(12, 6.2, 20, 7)
            c.moveTo(9, 6.5); c.lineTo(9, 5); c.quadraticCurveTo(9, 3.5, 10.5, 3.5)
            c.lineTo(13.5, 3.5); c.quadraticCurveTo(15, 3.5, 15, 5); c.lineTo(15, 6.5)
            c.moveTo(6, 7); c.lineTo(6.8, 18.3); c.quadraticCurveTo(7, 21, 9.5, 21)
            c.lineTo(14.5, 21); c.quadraticCurveTo(17, 21, 17.2, 18.3); c.lineTo(18, 7)
            c.moveTo(10, 11); c.lineTo(10, 17); c.moveTo(14, 11); c.lineTo(14, 17)
        } else if (name === "mapping" || name === "映射与过滤") {
            arrow(20, 7, 16, 4, 0); arrow(4, 17, 16, 4, Math.PI)
            filled = true
        } else if (name === "shield") {
            c.moveTo(11, 3.5); c.quadraticCurveTo(12, 3.2, 13, 3.5)
            c.lineTo(19.2, 5.8); c.quadraticCurveTo(20, 6.2, 20, 7.2); c.lineTo(20, 11.5)
            c.bezierCurveTo(20, 16.3, 15.5, 19.5, 12, 21)
            c.bezierCurveTo(8.5, 19.5, 4, 16.3, 4, 11.5); c.lineTo(4, 7.2)
            c.quadraticCurveTo(4, 6.2, 4.8, 5.8); c.closePath()
            c.moveTo(8, 12); c.lineTo(10.3, 14.3); c.quadraticCurveTo(11, 15, 11.7, 14.1); c.lineTo(16, 9)
        } else if (name === "trend" || name === "端口特征") {
            c.moveTo(3, 17); c.quadraticCurveTo(6, 12.3, 8.5, 11.4)
            c.quadraticCurveTo(9.3, 11.1, 10.1, 11.8); c.lineTo(12.3, 13.4)
            c.quadraticCurveTo(13, 14, 13.8, 13.2); c.bezierCurveTo(16, 11, 18, 7.7, 20.1, 5.9)
            arrowHead(21, 5, 5, -Math.PI / 4)
        } else if (name === "steps") {
            c.moveTo(3, 20); c.lineTo(7.5, 20); c.quadraticCurveTo(9, 20, 9, 18.5)
            c.lineTo(9, 15.5); c.quadraticCurveTo(9, 14, 10.5, 14)
            c.lineTo(13.5, 14); c.quadraticCurveTo(15, 14, 15, 12.5)
            c.lineTo(15, 9.5); c.quadraticCurveTo(15, 8, 16.5, 8)
            c.lineTo(19.5, 8); c.quadraticCurveTo(21, 8, 21, 6.5); c.lineTo(21, 3)
        } else if (name === "samples" || name === "检测记录") {
            roundedBox(5, 3, 14, 18, 2.8)
            c.moveTo(9, 8); c.quadraticCurveTo(12, 7.7, 15, 8)
            c.moveTo(9, 12); c.quadraticCurveTo(12, 11.7, 15, 12)
            c.moveTo(9, 16); c.quadraticCurveTo(11, 15.7, 13, 16)
        } else {
            // Links meet the outside of each node and never share a centre stem.
            c.moveTo(9.9, 8.45); c.bezierCurveTo(8.8, 10, 6.2, 12.5, 6, 14.9)
            c.moveTo(14.1, 8.45); c.bezierCurveTo(15.2, 10, 17.8, 12.5, 18, 14.9)
            c.moveTo(14.75, 5.5); c.arc(12, 5.5, 2.75, 0, Math.PI * 2); c.closePath()
            c.moveTo(8.25, 18.5); c.arc(5.5, 18.5, 2.75, 0, Math.PI * 2); c.closePath()
            c.moveTo(21.25, 18.5); c.arc(18.5, 18.5, 2.75, 0, Math.PI * 2); c.closePath()
        }
        if (filled) c.fill()
        else c.stroke()
        c.restore()
    }
}
