import QtQuick 2.12
import "."

Item {
    id: button
    implicitWidth: 40
    implicitHeight: 38
    signal clicked()

    Rectangle {
        anchors.centerIn: parent
        width: 30; height: 30; radius: 15
        color: touch.pressed ? Theme.border : Theme.surface
        scale: touch.pressed ? 0.94 : 1
        Behavior on scale { NumberAnimation { duration: 100 } }
        NATIcon {
            anchors.centerIn: parent
            width: 24; height: 24
            name: "back"; tint: Theme.textSecondary
        }
    }
    Accessible.role: Accessible.Button
    Accessible.name: "返回"
    Accessible.onPressAction: button.clicked()
    MouseArea { id: touch; anchors.fill: parent; onClicked: button.clicked() }
}
