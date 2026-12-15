import QtQuick 2.12
import "."

// Title + summary with a toggle. The whole row is the tap target so the control
// stays comfortable with the pen instead of relying on the small knob.
Item {
    id: row

    property string title: ""
    property string summary: ""
    property bool checked: false

    signal toggled(bool nextValue)

    implicitWidth: Theme.contentWidth
    implicitHeight: Math.max(Theme.tapMin, textColumn.implicitHeight)

    Column {
        id: textColumn

        anchors.left: parent.left
        anchors.right: toggleSlot.left
        anchors.rightMargin: 6
        anchors.verticalCenter: parent.verticalCenter
        spacing: 1

        Text {
            width: parent.width
            text: row.title
            color: Theme.textPrimary
            font.family: Theme.fontFamily
            font.pixelSize: Theme.fontLabel
            elide: Text.ElideRight
        }

        Text {
            width: parent.width
            text: row.summary
            visible: text.length > 0
            color: Theme.textMuted
            font.family: Theme.fontFamily
            font.pixelSize: Theme.fontCaption
            wrapMode: Text.WordWrap
        }
    }

    Toggle {
        id: toggleSlot

        anchors.right: parent.right
        anchors.verticalCenter: parent.verticalCenter
        width: 46
        height: 30
        checked: row.checked
        interactive: false
        opacity: tap.pressed ? 0.55 : 1
        Accessible.name: row.title
        Accessible.onPressAction: if (row.enabled) row.toggled(!row.checked)
    }

    MouseArea {
        id: tap
        anchors.fill: parent
        acceptedButtons: Qt.LeftButton
        enabled: row.enabled
        preventStealing: false
        onClicked: row.toggled(!row.checked)
    }
}
