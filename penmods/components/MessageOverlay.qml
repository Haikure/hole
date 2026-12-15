import QtQuick 2.12
import QtQuick.Layouts 1.12
import "."

Rectangle {
    id: overlay
    property string text: ""
    signal closeRequested()
    signal clearRequested()
    color: Theme.overlay

    MouseArea { anchors.fill: parent; onClicked: overlay.closeRequested() }
    Rectangle {
        anchors.centerIn: parent
        width: Math.min(292, overlay.width - 20)
        height: Math.min(150, overlay.height - 20)
        radius: Theme.radiusCard; color: Theme.surface
        border.width: 1; border.color: Theme.border
        MouseArea { anchors.fill: parent }
        RowLayout {
            x: 12; y: 10; width: parent.width - 24; spacing: 6
            NATIcon { name: "warning"; tint: Theme.warning; Layout.preferredWidth: 18; Layout.preferredHeight: 18 }
            Text { Layout.fillWidth: true; text: "连接提示"; color: Theme.textPrimary; font.family: Theme.fontFamily; font.pixelSize: Theme.fontTitle }
        }
        Flickable {
            x: 12; y: 36; width: parent.width - 24; height: parent.height - 82
            clip: true; contentWidth: width; contentHeight: message.implicitHeight
            boundsBehavior: Flickable.StopAtBounds
            Text {
                id: message; width: parent.width; text: overlay.text
                color: Theme.textSecondary; font.family: Theme.fontFamily
                font.pixelSize: Theme.fontLabel; wrapMode: Text.WrapAnywhere
            }
        }
        RowLayout {
            x: 12; y: parent.height - 38; width: parent.width - 24; spacing: 8
            ActionButton { Layout.fillWidth: true; Layout.preferredWidth: 1; text: "关闭"; variant: "quiet"; onClicked: overlay.closeRequested() }
            ActionButton { objectName: "clearMessage"; Layout.fillWidth: true; Layout.preferredWidth: 1; text: "清除提示"; iconName: "close"; onClicked: overlay.clearRequested() }
        }
    }
}
