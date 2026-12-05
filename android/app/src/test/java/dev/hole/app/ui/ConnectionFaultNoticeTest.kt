package dev.hole.app.ui

import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import dev.hole.app.config.ThemeMode
import dev.hole.corebridge.CoreFault
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.LooperMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [26])
@LooperMode(LooperMode.Mode.PAUSED)
class ConnectionFaultNoticeTest {
    @get:Rule val compose = createComposeRule()

    @Test fun adviceIsVisibleAndRawDiagnosticsCanBeExpanded() {
        compose.setContent { HoleTheme(ThemeMode.LIGHT, false) {
            ConnectionFaultNotice(CoreFault("peer_auth_failed", "original diagnostic", "对端认证未通过", "请核对房间密码"))
        } }
        compose.onNodeWithText("对端认证未通过").assertIsDisplayed()
        compose.onNodeWithText("请核对房间密码").assertIsDisplayed()
        compose.onNodeWithText("original diagnostic", substring = true).assertDoesNotExist()
        compose.onNodeWithText("查看详情").performClick()
        compose.onNodeWithText("peer_auth_failed\noriginal diagnostic").assertIsDisplayed()
        compose.onNodeWithText("收起详情").performClick()
        compose.onNodeWithText("original diagnostic", substring = true).assertDoesNotExist()
    }
}
