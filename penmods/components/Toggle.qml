import QtQuick 2.12
import "."

Item {
    id: control
    property bool checked: false
    property bool interactive: true
    signal toggled(bool nextValue)
    implicitWidth: 46
    implicitHeight: 30

    Rectangle {
        anchors.right: parent.right; anchors.verticalCenter: parent.verticalCenter
        width: 38; height: 22; radius: 11
        color: control.checked ? Theme.accent : Theme.trackOff
        border.width: control.checked ? 0 : 1; border.color: Theme.trackOffBorder
        opacity: control.enabled && !touch.pressed ? 1 : 0.55
        Behavior on color { ColorAnimation { duration: 140 } }
        Rectangle {
            x: control.checked ? parent.width - width - 3 : 3
            y: (parent.height - height) / 2
            width: 16; height: 16; radius: 8
            color: control.checked ? Theme.accentInk : Theme.knobOff
            Behavior on x { NumberAnimation { duration: 140; easing.type: Easing.OutCubic } }
        }
    }
    Accessible.role: Accessible.CheckBox
    Accessible.checkable: true
    Accessible.checked: control.checked
    Accessible.onPressAction: if (control.enabled && control.interactive) control.toggled(!control.checked)
    MouseArea { id: touch; anchors.fill: parent; enabled: control.interactive; preventStealing: false; onClicked: control.toggled(!control.checked) }
}
