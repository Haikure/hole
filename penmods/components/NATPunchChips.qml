import QtQuick 2.12
import QtQuick.Layouts 1.12
import "."

Flickable {
    id: chips
    property var options: []
    property string selectedValue: ""
    signal chosen(string value)
    implicitHeight: 30
    clip: true
    contentWidth: row.width; contentHeight: height
    flickableDirection: Flickable.HorizontalFlick
    boundsBehavior: Flickable.StopAtBounds
    Row {
        id: row
        spacing: 5
        Repeater {
            model: chips.options
            Rectangle {
                readonly property var entry: modelData
                readonly property bool selected: String(entry.value) === chips.selectedValue
                width: Math.max(38, labelRow.implicitWidth + 16); height: 28; radius: Theme.radius
                color: selected ? Theme.accentSoft : Theme.surfaceRaised
                border.width: selected ? 1 : 0; border.color: Theme.borderActive
                RowLayout {
                    id: labelRow
                    anchors.centerIn: parent; spacing: 4
                    NATIcon { visible: !!modelData.icon; name: modelData.icon || "network"; tint: parent.parent.selected ? Theme.accentText : Theme.textMuted; Layout.preferredWidth: 12; Layout.preferredHeight: 12 }
                    Text { text: modelData.label; color: parent.parent.selected ? Theme.accentText : Theme.textSecondary; font.family: Theme.fontFamily; font.pixelSize: Theme.fontCaption }
                }
                MouseArea { anchors.fill: parent; preventStealing: false; onClicked: chips.chosen(String(parent.entry.value)) }
                Accessible.role: Accessible.Button
                Accessible.name: entry.label
                Accessible.onPressAction: chips.chosen(String(entry.value))
            }
        }
    }
}
