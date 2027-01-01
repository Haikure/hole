package dev.hole.app.ui

import android.graphics.Bitmap
import android.graphics.HardwareRenderer
import android.graphics.RenderNode
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.layout.boundsInWindow
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performTouchInput
import kotlin.test.assertTrue
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.unit.dp
import dev.hole.app.config.ThemeMode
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
class RaisedPanelRenderTest {
    @get:Rule val compose = createAndroidComposeRule<ComponentActivity>()

    @Test fun panelUsesItsThemeSurfaceAcrossTheCard() {
        var mode by mutableStateOf(ThemeMode.LIGHT)
        var expected = 0
        var bounds = Rect.Zero
        compose.setContent {
            HoleTheme(mode, dynamic = false) {
                val fill = MaterialTheme.colorScheme.surfaceContainerLow
                androidx.compose.runtime.SideEffect { expected = fill.toArgb() }
                Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background).padding(32.dp)) {
                    RaisedPanel(Modifier.size(240.dp, 88.dp).onGloballyPositioned { bounds = it.boundsInWindow() }) {}
                }
            }
        }
        for (appearance in listOf(ThemeMode.LIGHT, ThemeMode.DARK)) {
            compose.runOnIdle { mode = appearance }
            val image = pixels()
            val width = compose.activity.window.decorView.width
            for (fraction in listOf(.25f, .75f)) {
                val x = (bounds.left + bounds.width * fraction).toInt()
                kotlin.test.assertEquals(expected, image[bounds.center.y.toInt() * width + x])
            }
        }
    }

    @Test fun longPressKeepsTheFeedbackInsideAllFourCorners() {
        var bounds = Rect.Zero
        compose.setContent {
            HoleTheme(ThemeMode.LIGHT, dynamic = false) {
                Box(Modifier.fillMaxSize().background(Color.White).padding(32.dp)) {
                    RaisedPanel(Modifier.size(240.dp, 88.dp).testTag("rounded-row")
                        .onGloballyPositioned { bounds = it.boundsInWindow() }, onClick = {}) {
                        Text("连接详情", Modifier.padding(20.dp))
                    }
                }
            }
        }
        val before = pixels()
        val stride = compose.activity.window.decorView.width
        val inset = (2 * compose.activity.resources.displayMetrics.density).toInt()
        val cornerIndices = listOf(bounds.left.toInt() + inset, bounds.right.toInt() - inset - 1).flatMap { x ->
            listOf(bounds.top.toInt() + inset, bounds.bottom.toInt() - inset - 1).map { y -> y * stride + x }
        }
        compose.mainClock.autoAdvance = false
        val row = compose.onNodeWithTag("rounded-row")
        row.performTouchInput { down(center) }
        compose.mainClock.advanceTimeBy(850)
        val held = pixels()
        row.performTouchInput { up() }
        for (at in cornerIndices) {
            val change = kotlin.math.abs(android.graphics.Color.red(before[at]) - android.graphics.Color.red(held[at]))
            assertTrue(change < 9, "长按时圆角外侧应只保留柔和阴影，像素 ${at % stride}, ${at / stride}，按前 ${before[at].toUInt().toString(16)}，按后 ${held[at].toUInt().toString(16)}")
        }
    }

    private fun pixels(): IntArray {
        compose.waitForIdle()
        compose.runOnIdle { compose.activity.window.decorView.invalidate() }
        compose.mainClock.advanceTimeByFrame()
        compose.waitForIdle()
        return compose.runOnIdle {
            val view = compose.activity.window.decorView
            val node = RenderNode("panel-comparison").apply { setPosition(0, 0, view.width, view.height) }
            view.draw(node.beginRecording(view.width, view.height))
            node.endRecording()
            val hardware = ReflectionHelpers.callStaticMethod<Bitmap>(
                HardwareRenderer::class.java, "createHardwareBitmap",
                ClassParameter.from(RenderNode::class.java, node),
                ClassParameter.from(Int::class.javaPrimitiveType, view.width),
                ClassParameter.from(Int::class.javaPrimitiveType, view.height),
            )
            val bitmap = requireNotNull(hardware.copy(Bitmap.Config.ARGB_8888, false))
            try {
                IntArray(bitmap.width * bitmap.height).also {
                    bitmap.getPixels(it, 0, bitmap.width, 0, 0, bitmap.width, bitmap.height)
                }
            } finally {
                bitmap.recycle()
                hardware.recycle()
                node.discardDisplayList()
            }
        }
    }
}
