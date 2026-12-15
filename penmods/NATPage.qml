import QtQuick 2.12
import QtQuick.Layouts 1.12
import "components"

PluginPage {
    id: natPage
    property var form: null
    objectName: "HoleNATPage"
    PageEntrance { target: scroll }
    Flickable {
        id: scroll
        objectName: "natScroll"
        anchors.fill: parent
        anchors.leftMargin: Theme.contentLeft; anchors.rightMargin: Theme.pageMargin
        anchors.topMargin: Theme.pageMargin; anchors.bottomMargin: Theme.pageMargin
        clip: true; contentWidth: width; contentHeight: content.height + 12
        boundsBehavior: Flickable.StopAtBounds
        NATPanel {
            id: content
            width: scroll.width
            report: natPage.form ? natPage.form.natReport : ({state: "idle", sections: []})
            errorText: holePlugin.lastError
            onStartRequested: {
                holePlugin.startNATProbe(JSON.stringify({stun_urls: natPage.form.parseList(natPage.form.stunUrls), nat_stun_urls: natPage.form.natStunUrls, interface_allowlist: natPage.form.parseList(natPage.form.interfaceAllowlist)}))
            }
            onCancelRequested: holePlugin.cancelNATProbe()
        }
    }
    Component.onCompleted: holePlugin.refresh()
}
