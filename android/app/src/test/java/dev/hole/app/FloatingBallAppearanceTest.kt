package dev.hole.app

import android.graphics.Bitmap
import android.graphics.HardwareRenderer
import android.graphics.RenderNode
import android.graphics.Rect
import android.graphics.drawable.RippleDrawable
import android.graphics.drawable.GradientDrawable
import android.os.Looper
import android.view.View
import android.view.ViewGroup
import android.view.WindowManager
import android.widget.Button
import android.widget.TextView
import androidx.compose.ui.graphics.toArgb
import dev.hole.app.config.ConfigRepository
import dev.hole.app.config.ThemePalette
import dev.hole.app.ui.materialPalette
import dev.hole.corebridge.CoreSnapshot
import dev.hole.corebridge.PeerSnapshot
import java.io.File
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.Robolectric
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.annotation.LooperMode
import org.robolectric.shadow.api.Shadow
import org.robolectric.shadows.ShadowSettings
import org.robolectric.shadows.ShadowWindowManagerImpl
import org.robolectric.util.ReflectionHelpers
import org.robolectric.util.ReflectionHelpers.ClassParameter

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35], qualifiers = "w393dp-h851dp-night-xhdpi")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@LooperMode(LooperMode.Mode.PAUSED)
class FloatingBallAppearanceTest {
    @Test fun expandedPanelFollowsSavedAppearanceAndLiveChanges() = runBlocking {
        val context = RuntimeEnvironment.getApplication()
        val repository = ConfigRepository(context)
        val saved = repository.load()
        repository.update { it.copy(themeMode = "dark", themeStyle = "material", dynamicColor = false, materialPalette = "green") }
        FloatingBallPreferences(context).setEnabled(true)
        ShadowSettings.setCanDrawOverlays(true)
        FloatingBallStateStore.publish(CoreSnapshot(runRequested = true, engineState = "running", signalState = "joined",
            mappings = listOf(dev.hole.corebridge.MappingSnapshot("ssh", "provide", "tcp", "active", tcpSessions = 3, udpSessions = 1)),
            peers = listOf(PeerSnapshot(peerId = "studio-laptop", state = "active", pathType = "direct", addressFamily = "IPv6", rttMs = "24", bytesSent = "36175872", bytesReceived = "98367488"),
                PeerSnapshot(peerId = "home-nas", state = "active", pathType = "relay", rttMs = "68"))))
        val controller = Robolectric.buildService(FloatingBallService::class.java).create()
        try {
            val service = controller.get()
            service.onStartCommand(null, 0, 1)
            val manager = Shadow.extract<ShadowWindowManagerImpl>(service.getSystemService(WindowManager::class.java))
            val root = manager.views.single() as ViewGroup
            val anchor = bounds(root)
            root.performClick()
            val panelRoot = manager.views.single { it !== root } as ViewGroup
            val panel = panelRoot.getChildAt(0) as FloatingBallSummaryPanel
            for ((mode, palette) in listOf("dark" to ThemePalette.GREEN, "light" to ThemePalette.ROSE)) {
                // Let the paused main looper finish the service's initial load
                // before starting a second repository transaction.
                if (mode == "light") repository.update { it.copy(themeMode = mode, materialPalette = palette.value) }
                val scheme = materialPalette(palette, mode == "dark")
                val deadline = System.nanoTime() + 5_000_000_000L
                fun buttonColor(): Int? {
                    val fill = panel.findViewWithTag<Button>("floating-run-action").background as RippleDrawable
                    return (fill.getDrawable(0) as GradientDrawable).color?.defaultColor
                }
                while (buttonColor() != scheme.primary.toArgb() && System.nanoTime() < deadline) {
                    shadowOf(Looper.getMainLooper()).idle()
                    Thread.sleep(5)
                }
                assertEquals(scheme.primary.toArgb(), buttonColor())
                assertEquals(scheme.onSurface.toArgb(), findTitle(panel)?.currentTextColor)
                assertTrue(FloatingBallStateStore.panelExpanded.value)
                shadowOf(Looper.getMainLooper()).idleFor(java.time.Duration.ofMillis(300))
                assertEquals(anchor, bounds(root))
                assertFalse(Rect.intersects(anchor, bounds(panelRoot)))
                capture(listOf(root, panelRoot), scheme.background.toArgb(), "floating-panel-$mode.png")
                assertTrue(panel.left > 0 && panel.top > 0)
                assertTrue(panel.right < panelRoot.width && panel.bottom < panelRoot.height)
            }
        } finally {
            controller.destroy()
            repository.update { saved }
            FloatingBallPreferences(context).setEnabled(false)
        }
    }

    private fun findTitle(view: View): TextView? {
        if (view is TextView && view.text.toString() == "hole") return view
        if (view is ViewGroup) for (i in 0 until view.childCount) findTitle(view.getChildAt(i))?.let { return it }
        return null
    }

    private fun bounds(view: View): Rect {
        val p = view.layoutParams as WindowManager.LayoutParams
        return Rect(p.x, p.y, p.x + p.width, p.y + p.height)
    }

    private fun capture(windows: List<View>, backdrop: Int, name: String) {
        val frame = Rect().apply { windows.forEach { union(bounds(it)) } }
        val margin = (12 * windows.first().resources.displayMetrics.density).toInt()
        frame.inset(-margin, -margin)
        val node = RenderNode("floating-preview").apply { setPosition(0, 0, frame.width(), frame.height()) }
        val canvas = node.beginRecording(frame.width(), frame.height())
        canvas.drawColor(backdrop)
        for (view in windows) {
            val rect = bounds(view)
            view.measure(View.MeasureSpec.makeMeasureSpec(rect.width(), View.MeasureSpec.EXACTLY),
                View.MeasureSpec.makeMeasureSpec(rect.height(), View.MeasureSpec.EXACTLY))
            view.layout(0, 0, rect.width(), rect.height())
            canvas.save()
            canvas.translate((rect.left - frame.left).toFloat(), (rect.top - frame.top).toFloat())
            view.draw(canvas)
            canvas.restore()
        }
        node.endRecording()
        val hardware = ReflectionHelpers.callStaticMethod<Bitmap>(HardwareRenderer::class.java, "createHardwareBitmap",
            ClassParameter.from(RenderNode::class.java, node), ClassParameter.from(Int::class.javaPrimitiveType, frame.width()),
            ClassParameter.from(Int::class.javaPrimitiveType, frame.height()))
        val bitmap = requireNotNull(hardware.copy(Bitmap.Config.ARGB_8888, false))
        val directory = File("build/outputs/theme-previews").apply { mkdirs() }
        File(directory, name).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        bitmap.recycle(); hardware.recycle(); node.discardDisplayList()
    }
}
