import QtQuick 2.12
import QtQuick.Layouts 1.12
import "."

Item {
    id: panel
    objectName: "HoleHomePanel"
    property string stateTitle: "尚未连接"
    property string identity: "先设置房间与设备"
    property bool connected: false
    property bool requested: false
    property bool detached: false
    property bool busy: false
    property var snapshot: ({})
    property string errorText: ""
    readonly property var peers: snapshot.peer_transports || []
    readonly property int onlinePeers: peers.filter(function(p) { return p.state === "active" || p.state === "switching" }).length
    readonly property int activeMappings: (snapshot.mappings || []).filter(function(m) { return m.state === "active" }).length
    readonly property int navigationWidth: Math.max(100, Math.min(180, Math.round((width - 30) * 13 / 29)))
    signal backRequested()
    signal toggleRequested()
    signal reloadRequested()
    signal messageRequested()
    signal navigate(string destination)
    implicitWidth: 320
    implicitHeight: 170

    BackButton { objectName: "homeBack"; x: 4; y: 3; onClicked: panel.backRequested() }
    Text {
        x: 48; y: 12; width: panel.navigationWidth - 68; height: 22
        text: "HOLE"; color: Theme.textSecondary
        font.family: Theme.fontFamily; font.pixelSize: 14; font.weight: Font.Medium
        font.letterSpacing: 1.5; verticalAlignment: Text.AlignVCenter
    }
    ActionButton {
        objectName: "homeReload"
        x: panel.navigationWidth - 22; y: 5; width: 32; height: 32
        iconName: "core"; variant: "quiet"
        Accessible.name: "重载核心"
        enabled: !panel.busy
        onClicked: panel.reloadRequested()
    }
    Column {
        objectName: "homeNavigation"
        x: 10; y: 44; width: panel.navigationWidth; spacing: 5
        Repeater {
            model: [{key: "devices", icon: "device", title: "设备"}, {key: "services", icon: "mapping", title: "服务"},
                {key: "network", icon: "network", title: "网络"}, {key: "settings", icon: "settings", title: "设置"}]
            delegate: Rectangle {
                objectName: "nav-" + modelData.key
                width: panel.navigationWidth
                height: Math.max(25, Math.min(38, Math.round((panel.height - 67) / 4)))
                radius: Theme.radiusSmall
                color: touch.pressed ? Theme.accentSoft : Theme.surface
                border.width: 1; border.color: touch.pressed ? Theme.borderActive : "transparent"
                scale: touch.pressed ? 0.97 : 1
                Behavior on scale { NumberAnimation { duration: 100 } }
                Behavior on color { ColorAnimation { duration: 90 } }
                NATIcon { x: 6; anchors.verticalCenter: parent.verticalCenter; width: 20; height: 20; name: modelData.icon; tint: touch.pressed ? Theme.accentText : Theme.textMuted }
                Text {
                    x: 33; width: parent.width - 55; height: parent.height; text: modelData.title
                    color: Theme.textSecondary; font.family: Theme.fontFamily; font.pixelSize: 12
                    verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
                }
                NATIcon { anchors.right: parent.right; anchors.rightMargin: 6; anchors.verticalCenter: parent.verticalCenter; width: 12; height: 12; name: "chevron"; tint: Theme.textMuted }
                Accessible.role: Accessible.Button
                Accessible.name: modelData.title
                Accessible.onPressAction: panel.navigate(modelData.key)
                MouseArea { id: touch; anchors.fill: parent; preventStealing: false; onClicked: panel.navigate(modelData.key) }
            }
        }
    }
    Rectangle {
        id: connectionCard
        objectName: "homeConnection"
        x: panel.navigationWidth + 20; y: 10
        width: panel.width - x - 10; height: panel.height - 20
        radius: Theme.radiusCard; color: Theme.surface
        border.width: 1
        border.color: panel.errorText.length > 0 ? Theme.warning : panel.connected ? Theme.borderActive : Theme.border
        Behavior on border.color { ColorAnimation { duration: 180 } }
        Text {
            x: 10; y: 8; width: parent.width - 42; height: 14
            text: panel.errorText.length > 0 ? "有连接提示" : "房间连接"
            color: panel.errorText.length > 0 ? Theme.warning : Theme.textMuted
            font.family: Theme.fontFamily; font.pixelSize: Theme.fontCaption; elide: Text.ElideRight
        }
        Rectangle {
            anchors.right: parent.right; anchors.rightMargin: 12; y: 12
            width: 5; height: 5; radius: 2.5
            visible: panel.errorText.length === 0
            color: panel.connected ? Theme.natGreen : panel.requested ? Theme.natYellow : Theme.statusIdle
        }
        ActionButton {
            objectName: "homeMessage"
            anchors.right: parent.right; anchors.rightMargin: 3; y: 2; width: 28; height: 26
            visible: panel.errorText.length > 0
            iconName: "warning"; variant: "quiet"; Accessible.name: "查看连接提示"
            onClicked: panel.messageRequested()
        }
        ConnectionIndicator {
            objectName: "homeConnectionIndicator"
            anchors.horizontalCenter: parent.horizontalCenter; y: 21
            width: 32; height: 32
            requested: panel.requested
            connected: panel.connected
        }
        Text {
            objectName: "homeState"
            x: 8; y: 55; width: parent.width - 16; height: 22; text: panel.stateTitle
            color: Theme.textPrimary; font.family: Theme.fontFamily; font.pixelSize: 16; font.weight: Font.Medium
            horizontalAlignment: Text.AlignHCenter; verticalAlignment: Text.AlignVCenter; elide: Text.ElideRight
        }
        Text {
            x: 8; y: 78; width: parent.width - 16; height: 12; text: panel.identity
            color: Theme.textMuted; font.family: Theme.fontFamily; font.pixelSize: Theme.fontCaption
            horizontalAlignment: Text.AlignHCenter; elide: Text.ElideMiddle
        }
        RowLayout {
            objectName: "homeStats"
            x: 10; width: parent.width - 20; height: 12; spacing: 3
            anchors.bottom: powerButton.top
            anchors.bottomMargin: 9
            NATIcon { name: "device"; tint: Theme.textMuted; Layout.preferredWidth: 11; Layout.preferredHeight: 11 }
            Text { text: panel.onlinePeers + " 台"; color: Theme.textSecondary; font.family: Theme.fontFamily; font.pixelSize: Theme.fontMicro }
            Item { Layout.fillWidth: true }
            NATIcon { name: "mapping"; tint: Theme.textMuted; Layout.preferredWidth: 11; Layout.preferredHeight: 11 }
            Text { text: panel.activeMappings + " 项可用"; color: Theme.textSecondary; font.family: Theme.fontFamily; font.pixelSize: Theme.fontMicro }
        }
        ActionButton {
            id: powerButton
            objectName: "homePower"
            x: 10; y: parent.height - 36; width: parent.width - 20; height: 28
            text: panel.detached ? "重新接管" : panel.requested ? "停止连接" : "启动连接"
            iconName: "power"; variant: panel.requested ? "secondary" : "primary"
            enabled: !panel.busy
            onClicked: panel.toggleRequested()
        }
    }
}
