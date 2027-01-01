package dev.hole.app.ui

import android.graphics.Bitmap
import android.graphics.HardwareRenderer
import android.graphics.RenderNode
import androidx.compose.foundation.background
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.test.filters.SdkSuppress
import androidx.compose.material3.SnackbarHostState
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.unit.Density
import dev.hole.app.ConfigUiState
import dev.hole.app.config.ConnectionSettings
import dev.hole.app.config.ConsumeEntry
import dev.hole.app.config.ProvideEntry
import dev.hole.app.config.StoredConfig
import dev.hole.app.config.ThemeMode
import dev.hole.app.config.ThemePalette
import dev.hole.corebridge.CoreSnapshot
import dev.hole.corebridge.PeerSnapshot
import dev.hole.corebridge.MappingSnapshot
import dev.hole.corebridge.NetworkSnapshot
import java.io.File
import kotlin.test.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.annotation.LooperMode
import org.robolectric.util.ReflectionHelpers
import org.robolectric.util.ReflectionHelpers.ClassParameter

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w393dp-h851dp-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@LooperMode(LooperMode.Mode.PAUSED)
class ThemeRenderTest {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    private fun capture(name: String) {
        val directory = File("build/outputs/theme-previews").apply { mkdirs() }
        if (compose.mainClock.autoAdvance) {
            compose.mainClock.advanceTimeByFrame()
            compose.waitForIdle()
            compose.mainClock.advanceTimeBy(600)
            compose.waitForIdle()
        }
        compose.runOnIdle { compose.activity.window.decorView.invalidate() }
        compose.mainClock.advanceTimeByFrame()
        compose.waitForIdle()
        compose.runOnIdle {
            val view = compose.activity.window.decorView
            val node = RenderNode("theme-preview").apply { setPosition(0, 0, view.width, view.height) }
            view.draw(node.beginRecording(view.width, view.height))
            node.endRecording()
            val hardware = ReflectionHelpers.callStaticMethod<Bitmap>(
                HardwareRenderer::class.java,
                "createHardwareBitmap",
                ClassParameter.from(RenderNode::class.java, node),
                ClassParameter.from(Int::class.javaPrimitiveType, view.width),
                ClassParameter.from(Int::class.javaPrimitiveType, view.height),
            )
            val bitmap = requireNotNull(hardware.copy(Bitmap.Config.ARGB_8888, false))
            val pixels = IntArray(bitmap.width * bitmap.height)
            bitmap.getPixels(pixels, 0, bitmap.width, 0, 0, bitmap.width, bitmap.height)
            File(directory, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
            bitmap.recycle()
            hardware.recycle()
            node.discardDisplayList()
            assertTrue(pixels.asSequence().distinct().take(33).count() > 32, "$name 应包含完整页面，而非空白截图")
        }
    }

    @Test
    fun renderDashboardMetrics() {
        val config = ConfigUiState(loaded = true, config = StoredConfig(
            connection = ConnectionSettings(room = "工作室", deviceName = "Pixel 8"),
        ))
        val desk = PeerSnapshot(platform = "desktop", peerId = "studio-laptop", transportId = "laptop", generation = "1",
            state = "active", pathType = "direct", addressFamily = "IPv6", rttMs = "28")
        val nas = PeerSnapshot(platform = "cli", peerId = "home-nas", transportId = "nas", generation = "1",
            state = "active", pathType = "relay", addressFamily = "IPv4", rttMs = "68")
        var snapshot by mutableStateOf(CoreSnapshot(
            nativeReady = true, configured = true, runRequested = true, engineState = "running", signalState = "joined",
            network = NetworkSnapshot(transport = "Wi-Fi", available = true, validated = true),
            mappings = listOf(MappingSnapshot("ssh", "provide", "tcp", "active")),
            peers = listOf(desk, nas), sampledAtMillis = 0L,
        ))
        var mode by mutableStateOf(ThemeMode.LIGHT)
        compose.activity.enableEdgeToEdge()
        compose.setContent {
            HoleTheme(mode, dynamic = false, palette = ThemePalette.BLUE) {
                FloatingAppFrame("home", {}, snapshot, true, {}) {
                    HomeScreen(snapshot, config, null, onOpenSettings = {})
                }
            }
        }
        val up = listOf(210, 540, 320, 830, 620, 760, 370, 960, 640, 520)
        val down = listOf(920, 1130, 790, 1420, 1140, 1740, 1250, 1890, 1580, 1370)
        val rtt = listOf(21, 27, 19, 35, 43, 28, 33, 50, 31, 24)
        var sent = 0L
        var received = 0L
        repeat(60) { tick ->
            sent += up[tick / 6] * 1_500L
            received += down[tick / 6] * 1_500L
            compose.runOnIdle {
                snapshot = snapshot.copy(sampledAtMillis = (tick + 1) * 1_500L, peers = listOf(
                    desk.copy(rttMs = rtt[tick / 2 % 10].toString(), bytesSent = sent.toString(), bytesReceived = received.toString()),
                    nas.copy(bytesSent = (sent / 4).toString(), bytesReceived = (received / 4).toString()),
                ))
            }
        }
        for (appearance in listOf(ThemeMode.LIGHT, ThemeMode.DARK)) {
            compose.runOnIdle { mode = appearance }
            compose.onNodeWithTag("home-local-node").performClick()
            capture("home-bandwidth-${appearance.value}.png")
            compose.onNodeWithTag("home-peer-laptop").performClick()
            compose.onNodeWithText("studio-laptop · 往返延迟").assertExists()
            capture("home-rtt-${appearance.value}.png")
        }
    }

    @Test
    @SdkSuppress(minSdkVersion = 35)
    fun renderThemeAndEditScreens() {
        var mode by mutableStateOf(ThemeMode.LIGHT)
        var screen by mutableStateOf("settings")
        var fontScale by mutableStateOf(1f)
        var palette by mutableStateOf(ThemePalette.BLUE)
        var previewRunning by mutableStateOf(true)
        var previewSignal by mutableStateOf("joined")
        val previewTrafficBytes = 3_000_000L
        var previewUndo by mutableStateOf(false)
        val previewSnackbar = SnackbarHostState()
        val base = StoredConfig(
            connection = ConnectionSettings(serverUrl = "wss://example.test/ws", room = "studio", deviceName = "android-preview"),
            provide = listOf(ProvideEntry("provide-preview", "ssh", "tcp", "127.0.0.1", 22)),
            consume = listOf(ConsumeEntry("consume-preview", "web", "127.0.0.1", 8080)),
        )
        compose.setContent {
            HoleTheme(mode, dynamic = false, palette = palette) {
                CompositionLocalProvider(LocalDensity provides Density(LocalDensity.current.density, fontScale)) {
                    val homeSnapshot = CoreSnapshot(
                        nativeReady = true,
                        configured = true,
                        runRequested = previewRunning,
                        engineState = if (previewRunning) "running" else "stopped",
                        signalState = if (previewRunning) previewSignal else "disconnected",
                        provideCount = 1,
                        consumeCount = 1,
                        network = NetworkSnapshot(transport = "Wi-Fi", interfaceName = "wlan0", available = true, validated = true),
                        peers = listOf(
                            PeerSnapshot(
                                peerId = "studio-laptop", transportId = "preview-laptop", generation = "1",
                                profile = "ice-quic-mux-v1", state = "active", phase = "direct", pathType = "direct",
                                rttMs = "24", bytesSent = previewTrafficBytes.toString(), bytesReceived = (previewTrafficBytes * 2).toString(),
                            ),
                            PeerSnapshot(
                                peerId = "home-nas", transportId = "preview-nas", generation = "1",
                                profile = "ice-quic-mux-v1", state = "active", phase = "relay", pathType = "relay",
                                rttMs = "58", bytesSent = (previewTrafficBytes / 2).toString(), bytesReceived = (previewTrafficBytes * 3).toString(),
                            ),
                        ),
                        mappings = listOf(
                            MappingSnapshot("ssh", "provide", "tcp", "active", tcpSessions = 3),
                            MappingSnapshot("web", "consume", "udp", "active", udpSessions = 2),
                        ),
                    )
                    val configState = ConfigUiState(
                        loaded = true,
                        config = base.copy(themeMode = mode.value, dynamicColor = false, materialPalette = palette.value,
                            consume = if (previewUndo) emptyList() else base.consume),
                    )
                    FloatingAppFrame(
                        route = if (screen == "hub") "settings" else if (screen == "settings") "connection-settings" else screen,
                        onNavigate = { screen = if (it == "settings") "hub" else it }, snapshot = homeSnapshot,
                        enabled = true, onToggleRun = { previewRunning = it },
                        snackbarHostState = previewSnackbar,
                    ) {
                    PageMotion(screen, false) { page ->
                    when (page) {
                        "hub" -> SettingsHub {}
                        "appearance" -> ThemeSection(dev.hole.app.config.ThemeStyle.MATERIAL, mode, false, {}, { mode = it }, {}, palette, { palette = it })
                        "home" -> HomeScreen(
                            snapshot = homeSnapshot,
                            configState = configState, commandError = null,
                            snackbarHostState = remember { SnackbarHostState() },
                            onOpenSettings = {},
                        )
                        "provide" -> ProvideEditScreen("provide-preview", configState, onSave = {}, onDelete = {}, onBack = {})
                        "consume" -> ConsumeEditScreen("consume-preview", configState, onSave = {}, onDelete = {}, onBack = {})
                        "details" -> RuntimeDetailsScreen(
                            snapshot = CoreSnapshot(nativeReady = true, configured = true, runRequested = true, engineState = "running", signalState = "joined", startedAt = java.time.Instant.now().minusSeconds(240).toString(), coreVersion = "fixture-core-version", apiVersion = 1, sessionProtocol = 2,
                                networkChanges = "2", networkBinding = true,
                                peers = listOf(PeerSnapshot(peerId="desktop",transportId="preview-peer",generation="3",profile="ice-quic-mux-v1",state="active",phase="direct",pathType="direct",addressFamily="IPv4",rttMs="12",mappingCount=1,activeChannels=1,bytesSent="2097152",bytesReceived="10485760",localAddress="192.168.1.20:40000",remoteAddress="192.168.1.21:50000")),
                                network = NetworkSnapshot("4294967397", "Wi-Fi", "wlan0", listOf("2001:db8::1234", "192.168.1.22"), listOf("2001:db8::53"), true, true, false),
                                mappings = listOf(MappingSnapshot("ssh", "provide", "tcp", "active", "127.0.0.1:22", "desktop", "[2001:db8::1234]:55140"))),
                            config = configState, commandError = null, onBack = {}, onReconnect = {}, onExport = {}, onBackground = {},
                        )
                        "transport" -> TransportSettingsScreen(configState,onSave={_,_,_,_,_->null},onBack={})
                        "config" -> ConfigOverviewScreen(
                            configState = configState,
                            onAddProvide = {}, onEditProvide = {}, onAddConsume = {}, onEditConsume = {},
                            onToggleProvide = { _, _ -> }, onToggleConsume = { _, _ -> },
                            onDeleteProvide = {}, onDeleteConsume = {}, onBack = {},
                        )
                        "voice" -> VoiceScreen(CoreSnapshot(voice = dev.hole.corebridge.VoiceSnapshot(enabled = true, state = "active")), configState, onVoiceEnabledChange = {}, onMutedChange = {}, onRequestMicrophone = {}, onBack = {})
                        "background" -> BackgroundScreen(onBack = {})
                        "transfer" -> ConfigTransferScreen(configState, onImport = {}, onBack = {})
                        else -> SettingsScreen(
                            configState = configState, onSave = { _, _, _, _, _, _, _, _ -> null },
                            onThemeStyleChange = {}, onThemeModeChange = { mode = it },
                            onDynamicColorChange = {}, onBack = {},
                            onPaletteChange = { palette = it },
                        )
                    }
                    }
                    }
                    LaunchedEffect(previewUndo) {
                        if (previewUndo) previewSnackbar.showUndoSnackbar("已删除「web」")
                    }
                }
            }
        }
        for (appearance in listOf(ThemeMode.LIGHT, ThemeMode.DARK)) {
            for (page in listOf("hub", "appearance", "settings", "home", "provide", "consume", "details", "background", "transfer", "transport", "config", "voice")) {
                compose.runOnIdle { mode = appearance; screen = page }
                compose.waitForIdle()
                capture("theme-${appearance.value}-$page.png")
            }
        }
        for (color in ThemePalette.entries) {
            for (appearance in listOf(ThemeMode.LIGHT, ThemeMode.DARK)) {
                compose.runOnIdle { mode = appearance; screen = "home"; palette = color }
                capture("material-${appearance.value}-${color.value}-home.png")
            }
        }
        for (appearance in listOf(ThemeMode.LIGHT, ThemeMode.DARK)) {
            for (phase in listOf("offline", "connecting", "joining", "joined")) {
                compose.runOnIdle { mode = appearance; screen = "home"; palette = ThemePalette.BLUE; previewRunning = phase != "offline"; previewSignal = phase }
                capture("status-${appearance.value}-$phase.png")
            }
        }
        compose.runOnIdle { mode = ThemeMode.LIGHT; screen = "config"; palette = ThemePalette.BLUE; previewUndo = true }
        capture("service-undo-light.png")
        compose.runOnIdle { previewSnackbar.currentSnackbarData?.dismiss(); previewUndo = false }
        compose.runOnIdle { mode = ThemeMode.LIGHT; screen = "settings"; fontScale = 2f }
        capture("material-large-font-settings.png")
        compose.runOnIdle { screen = "details" }
        compose.waitForIdle()
        capture("material-large-font-details.png")
        compose.runOnIdle { screen = "transport" }
        compose.waitForIdle()
        capture("material-large-font-transport.png")
        compose.runOnIdle { screen = "home" }
        compose.waitForIdle()
        capture("material-large-font-home.png")
        compose.runOnIdle { mode = ThemeMode.LIGHT; screen = "home"; fontScale = 1f; palette = ThemePalette.BLUE; previewRunning = false }
        compose.waitForIdle()
        compose.mainClock.autoAdvance = false
        compose.onNodeWithTag("navigation-track").performTouchInput { down(Offset(width * .1f, centerY)) }
        for (frame in 0..8) {
            compose.onNodeWithTag("navigation-track").performTouchInput { moveTo(Offset(width * (.1f + frame * .1f), centerY), 60) }
            compose.mainClock.advanceTimeBy(60)
            capture("motion-dock-%02d.png".format(frame))
        }
        compose.onNodeWithTag("navigation-track").performTouchInput { up() }
        for (frame in 9..16) {
            compose.mainClock.advanceTimeBy(48)
            capture("motion-dock-%02d.png".format(frame))
        }
        compose.runOnIdle { screen = "home"; previewRunning = true; previewSignal = "connecting" }
        for (frame in 17..27) {
            compose.mainClock.advanceTimeBy(48)
            capture("motion-dock-%02d.png".format(frame))
        }
        compose.runOnIdle { previewSignal = "joined" }
        for (frame in 28..38) {
            compose.mainClock.advanceTimeBy(48)
            capture("motion-dock-%02d.png".format(frame))
        }
        compose.mainClock.autoAdvance = true
    }
}
