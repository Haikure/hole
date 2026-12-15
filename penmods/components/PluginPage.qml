import QtQuick 2.12
import "qrc:/qml/commons"
import "."

// Use the host page lifecycle with a floating back button.
YPage {
    id: page
    signal backButtonClickedCallback()
    clip: true
    focus: true
    property bool leaving: false

    function returnToParent() {
        if (leaving) return
        leaving = true
        backButtonClickedCallback()
        backButtonClicked()
    }
    Keys.onEscapePressed: returnToParent()
    Keys.onBackPressed: returnToParent()

    Rectangle { anchors.fill: parent; color: Theme.background }
    BackButton { objectName: "pageBack"; x: 4; y: 3; z: 20; onClicked: page.returnToParent() }
}
