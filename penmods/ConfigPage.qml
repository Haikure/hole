import QtQuick 2.12
import QtQuick.Layouts 1.12
import "components"

PluginPage {
    id: configPage

    property var form: null
    property var hostKeyboard: null
    property var provideModel: null
    property var consumeModel: null
    property string selectedKind: "provide"
    readonly property var selectedModel: selectedKind === "provide" ? provideModel : consumeModel

    objectName: "HoleConfigPage"
    PageEntrance { target: scroll }

    Flickable {
        id: scroll
        objectName: "configScroll"

        anchors.top: parent.top
        anchors.bottom: parent.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: Theme.contentLeft
        anchors.rightMargin: Theme.pageMargin
        anchors.topMargin: Theme.pageMargin
        anchors.bottomMargin: Theme.pageMargin
        clip: true
        contentWidth: width
        contentHeight: configColumn.height + Theme.spacing
        interactive: true
        pressDelay: 0
        boundsBehavior: Flickable.StopAtBounds

        ColumnLayout {
            id: configColumn

            width: scroll.width
            spacing: Theme.spacing

            PageHeading {
                Layout.fillWidth: true
                title: "服务"; iconName: "mapping"
                subtitle: (configPage.selectedModel ? configPage.selectedModel.count : 0)
                          + " 项" + (configPage.form && configPage.form.saveState ? " · " + configPage.form.saveState : "")
            }
            ChoiceRow {
                Layout.fillWidth: true
                controlHeight: 28
                options: [{value: "provide", label: "提供服务"}, {value: "consume", label: "使用服务"}]
                selected: configPage.selectedKind
                onChosen: { configPage.selectedKind = nextValue; scroll.contentY = 0 }
            }

            MappingSection {
                Layout.fillWidth: true
                form: configPage.form
                mappingModel: configPage.provideModel
                mappingKind: "provide"
                visible: configPage.selectedKind === "provide"
                withProtocol: true
                hostKeyboard: configPage.hostKeyboard
            }

            MappingSection {
                Layout.fillWidth: true
                form: configPage.form
                mappingModel: configPage.consumeModel
                mappingKind: "consume"
                visible: configPage.selectedKind === "consume"
                withProtocol: false
                hostKeyboard: configPage.hostKeyboard
            }
        }
    }
}
