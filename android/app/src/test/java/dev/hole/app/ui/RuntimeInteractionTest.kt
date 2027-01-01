package dev.hole.app.ui

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Text
import androidx.compose.material3.SnackbarHostState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.Alignment
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.v2.createComposeRule
import dev.hole.app.ConfigUiState
import dev.hole.app.config.StoredConfig
import dev.hole.app.config.ThemeMode
import dev.hole.corebridge.CoreSnapshot
import dev.hole.corebridge.PeerSnapshot
import kotlin.test.assertEquals
import kotlin.test.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.LooperMode

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [26])
@LooperMode(LooperMode.Mode.PAUSED)
class RuntimeInteractionTest {
    @get:Rule val compose = createComposeRule()
    @Test fun dashboardStartsServiceWithoutOpeningDetails() {
        var toggles = 0
        var opened = 0
        var destination = ""
        compose.setContent {
            HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
              FloatingAppFrame("home", {}, CoreSnapshot(runRequested = true), true, { toggles++ }) {
                HomeScreen(
                    snapshot = CoreSnapshot(nativeReady = true, runRequested = true, engineState = "running", signalState = "joined"),
                    configState = ConfigUiState(loaded = true), commandError = null, snackbarHostState = remember { SnackbarHostState() },
                    onOpenSettings = {}, onOpenDetails = { opened++ },
                    onNavigate = { destination = it },
                )
              }
            }
        }
        compose.onNodeWithText("已确认配置").assertDoesNotExist()
        compose.onNodeWithText("#123456").assertDoesNotExist()
        compose.onNodeWithTag("run-control").performClick()
        compose.runOnIdle { assertEquals(1, toggles); assertEquals(0, opened) }
        compose.onNodeWithText("查看运行详情 ›").assertDoesNotExist()
        compose.onNodeWithTag("dashboard").performScrollToNode(hasTestTag("home-connection-graph"))
        compose.onNodeWithText("TCP 会话").assertDoesNotExist()
        compose.onNodeWithTag("dashboard").performScrollToNode(hasText("NAT 检测"))
        compose.onNodeWithText("NAT 检测").performScrollTo().performClick()
        compose.runOnIdle { assertEquals("nat-detection", destination) }
    }

    @Test fun horizontalSwitchDragChangesStateAndTapStillWorks() {
        var checked by mutableStateOf(false)
        compose.setContent {
            HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
                HoleSwitch(checked, { checked = it }, "滑动开关")
            }
        }
        val toggle = compose.onNodeWithContentDescription("滑动开关")
        toggle.performTouchInput {
            down(Offset(width * .24f, centerY))
            moveTo(Offset(width * .82f, centerY), 120)
            up()
        }
        compose.runOnIdle { assertEquals(true, checked) }
        toggle.performTouchInput {
            down(Offset(width * .82f, centerY))
            moveTo(Offset(width * .22f, centerY), 120)
            up()
        }
        compose.runOnIdle { assertEquals(false, checked) }
        toggle.performClick()
        compose.runOnIdle { assertEquals(true, checked) }
    }

    @Test fun swipingAMappingSwitchKeepsTheRowAndSwipingItsTitleDeletesIt() {
        var enabled by mutableStateOf(true)
        var deleted by mutableStateOf(false)
        var edits = 0
        compose.setContent {
            HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
                if (!deleted) MappingRow("ssh", "本机端口 22", null, enabled = enabled, onToggle = { enabled = it },
                    onEdit = { edits++ }, onDelete = { deleted = true })
            }
        }
        compose.onNodeWithContentDescription("启用 ssh").performTouchInput { swipeLeft() }
        compose.runOnIdle { assertEquals(false, enabled); assertEquals(false, deleted) }
        compose.onNodeWithText("ssh").performTouchInput { swipeLeft(startX = width * .9f, endX = 0f) }
        compose.runOnIdle { assertEquals(true, deleted); assertEquals(0, edits) }
    }

    @Test fun commonButtonFollowsHorizontalDragWithoutAccidentallyClicking() {
        var clicks = 0
        compose.setContent {
            HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
                HoleButton("拖动按钮", { clicks++ }, Modifier.testTag("drag-feedback-button"))
            }
        }
        val button = compose.onNodeWithTag("drag-feedback-button")
        button.performTouchInput {
            down(center)
            moveTo(Offset(width * .8f, centerY), 120)
            up()
        }
        compose.runOnIdle { assertEquals(0, clicks) }
        button.performClick()
        compose.runOnIdle { assertEquals(1, clicks) }
    }

    @Test fun tappingAConnectionGraphPeerSelectsRttAndLocalNodeRestoresBandwidth() {
        val peer = PeerSnapshot(
            peerId = "laptop", transportId = "peer-1", generation = "1", state = "active",
            profile = "ice-quic-mux-v1", pathType = "direct", phase = "direct", rttMs = "24",
            bytesSent = "1000", bytesReceived = "2000",
        )
        compose.setContent {
            HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
                HomeScreen(
                    snapshot = CoreSnapshot(configured = true, runRequested = true, engineState = "running", signalState = "joined", peers = listOf(peer)),
                    configState = ConfigUiState(loaded = true, config = StoredConfig()), commandError = null,
                    onOpenSettings = {},
                )
            }
        }
        val list = compose.onNodeWithTag("dashboard")
        list.performScrollToNode(hasTestTag("home-peer-peer-1"))
        compose.onNodeWithTag("home-peer-peer-1").performScrollTo().performClick()
        list.performScrollToNode(hasText("laptop · 往返延迟"))
        compose.onNodeWithText("laptop · 往返延迟").assertExists()
        compose.onNodeWithTag("home-metric-value").assertTextEquals("24 ms")
        list.performScrollToNode(hasTestTag("home-local-node"))
        compose.onNodeWithTag("home-local-node").performScrollTo().performClick()
        list.performScrollToNode(hasText("本机总带宽"))
    }
    @Test fun firstSaveValidatesRatherThanSavingAnInvalidDraft() {
        var saved = 0
        compose.setContent { HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
            ProvideEditScreen(null, ConfigUiState(loaded = true, config = StoredConfig()), onSave = { saved++ }, onDelete = {}, onBack = {})
        } }
        compose.onNodeWithContentDescription("保存").performClick()
        compose.runOnIdle { assertEquals(0, saved) }
        compose.onNode(hasSetTextAction() and hasText("映射 ID")).performScrollTo().performTextReplacement("ssh")
        compose.onNode(hasSetTextAction() and hasText("服务地址")).performScrollTo().performTextReplacement("127.0.0.1")
        compose.onNode(hasSetTextAction() and hasText("服务端口")).performScrollTo().performTextReplacement("22")
        compose.onNodeWithContentDescription("保存").performClick()
        compose.runOnIdle { assertEquals(1, saved) }
    }
    @Test fun runControlRespondsToBothSwipeDirections() {
        var running by mutableStateOf(false)
        val changes = mutableListOf<Boolean>()
        compose.setContent {
            HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    FloatingRunControl(CoreSnapshot(runRequested = running), true, { running = it; changes += it }, true)
                }
            }
        }
        val button = compose.onNodeWithTag("run-control")
        button.performTouchInput { swipeRight() }
        button.performTouchInput { swipeRight() }
        button.performTouchInput { swipeLeft() }
        compose.runOnIdle { assertEquals(listOf(true, false), changes) }
    }

    @Test fun draggingRunControlDoesNotToggleAndTapStillWorks() {
        var toggles = 0
        compose.setContent {
            HoleTheme(mode = ThemeMode.LIGHT, dynamic = false) {
                Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    FloatingRunControl(CoreSnapshot(), true, { toggles++ }, docked = true)
                }
            }
        }
        val button = compose.onNodeWithTag("run-control")
        button.performTouchInput {
            down(center)
            moveTo(center + Offset(width * .42f, 0f), 240)
            moveTo(center, 240)
            up()
        }
        compose.runOnIdle { assertEquals(0, toggles) }
        button.performTouchInput { click() }
        compose.runOnIdle { assertEquals(1, toggles) }
        button.performTouchInput {
            down(center)
            moveTo(center + Offset(0f, height.toFloat()), 240)
            cancel()
        }
        compose.runOnIdle { assertEquals(1, toggles) }
        button.performTouchInput { click() }
        compose.runOnIdle { assertEquals(2, toggles) }
    }
    @Test fun enteringAndReturningUseOppositeMotionAndRemoveOldPage() {
        var route by mutableStateOf("home")
        var back by mutableStateOf(false)
        compose.setContent { PageMotion(route, back) { page -> Box(Modifier.fillMaxSize().testTag(page)) { Text(page) } } }
        compose.mainClock.autoAdvance = false
        compose.runOnIdle { route = "provide/" }
        compose.mainClock.advanceTimeByFrame()
        compose.waitForIdle()
        compose.mainClock.advanceTimeBy(160)
        assertTrue(compose.onNodeWithTag("provide/").getUnclippedBoundsInRoot().left.value > 0)
        compose.mainClock.advanceTimeBy(400)
        assertEquals(0f, compose.onNodeWithTag("provide/").getUnclippedBoundsInRoot().left.value)
        compose.runOnIdle { back = true; route = "home" }
        compose.mainClock.advanceTimeByFrame()
        compose.waitForIdle()
        compose.mainClock.advanceTimeBy(160)
        assertTrue(compose.onNodeWithTag("home").getUnclippedBoundsInRoot().left.value < 0)
        compose.mainClock.advanceTimeBy(400)
        compose.onNodeWithTag("provide/").assertDoesNotExist()
        assertEquals(0f, compose.onNodeWithTag("home").getUnclippedBoundsInRoot().left.value)
    }
    @Test fun rapidPrimaryPageSwitchesSettleOnTheLatestDestination() {
        var route by mutableStateOf("home")
        compose.setContent { PageMotion(route, false) { page -> Box(Modifier.fillMaxSize().testTag(page)) { Text(page) } } }
        compose.mainClock.autoAdvance = false
        for (destination in listOf("details", "settings", "config", "voice", "home")) {
            compose.runOnIdle { route = destination }
            compose.mainClock.advanceTimeByFrame()
            compose.mainClock.advanceTimeBy(48)
        }
        compose.mainClock.advanceTimeBy(400)
        compose.onNodeWithTag("home").assertIsDisplayed()
        for (destination in primaryRoutes - "home") compose.onNodeWithTag(destination).assertDoesNotExist()
    }
}
