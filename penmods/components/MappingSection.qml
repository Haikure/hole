import QtQuick 2.12
import QtQuick.Layouts 1.12
import "."

// A mapping section owns the delegate plumbing. Main.qml only supplies the
// model and controller, which keeps model writes in one place.
ColumnLayout {
    id: mappings
    implicitWidth: Theme.contentWidth
    spacing: Theme.cardSpacing

    property var form: null
    property var mappingModel: null
    property var hostKeyboard: null
    property string mappingKind: "provide"
    property bool withProtocol: true

    Repeater {
        model: mappings.mappingModel

        delegate: MappingCard {
            Layout.fillWidth: true
            kind: mappings.mappingKind
            withProtocol: mappings.withProtocol
            hostKeyboard: mappings.hostKeyboard
            entryId: mappingId
            entryActive: active
            entryProtocol: protocol
            entryAddr: addr
            entryPort: port
            entryPortInvalid: entryActive && mappings.form && !mappings.form.isPort(port)
            entryIssue: entryActive && mappings.form
                         ? mappings.form.rowIssue(entryId, entryPort, entryAddr,
                                                  mappings.mappingKind === "provide" ? "提供映射" : "使用映射",
                                                  mappings.mappingKind === "consume")
                         : ""
            onIdEdited: function(nextValue) {
                if (mappings.mappingKind === "provide") mappings.form.setProvide(index, "mappingId", nextValue)
                else mappings.form.setConsume(index, "mappingId", nextValue)
            }
            onProtocolChosen: function(nextValue) { mappings.form.setProvide(index, "protocol", nextValue) }
            onAddrEdited: function(nextValue) {
                if (mappings.mappingKind === "provide") mappings.form.setProvide(index, "addr", nextValue)
                else mappings.form.setConsume(index, "addr", nextValue)
            }
            onPortEdited: function(nextValue) {
                if (mappings.mappingKind === "provide") mappings.form.setProvide(index, "port", nextValue)
                else mappings.form.setConsume(index, "port", nextValue)
            }
            onActiveToggled: function(nextValue) {
                if (mappings.mappingKind === "provide") mappings.form.setProvide(index, "active", nextValue)
                else mappings.form.setConsume(index, "active", nextValue)
            }
            onRemoved: {
                if (mappings.mappingKind === "provide") mappings.form.removeProvide(index)
                else mappings.form.removeConsume(index)
            }
        }
    }

    Text {
        Layout.fillWidth: true
        Layout.preferredHeight: visible ? implicitHeight : 0
        visible: !mappings.mappingModel || mappings.mappingModel.count === 0
        text: mappings.mappingKind === "provide"
              ? "把本机服务共享给房间内的设备。"
              : "把远端服务接入本机端口。"
        color: Theme.textMuted
        font.family: Theme.fontFamily
        font.pixelSize: Theme.fontCaption
        wrapMode: Text.WordWrap
    }

    ActionButton {
        objectName: "mappingAdd"
        Layout.fillWidth: true
        Layout.preferredHeight: 28
        text: mappings.mappingKind === "provide" ? "新增提供映射" : "新增使用映射"
        variant: "secondary"
        iconName: "plus"
        onClicked: {
            if (mappings.mappingKind === "provide") mappings.form.addProvide()
            else mappings.form.addConsume()
        }
    }
}
