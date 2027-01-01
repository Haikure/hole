package dev.hole.app

import android.animation.ValueAnimator
import android.content.Context
import android.content.Intent
import android.graphics.Color
import android.graphics.PixelFormat
import android.graphics.Point
import android.graphics.drawable.GradientDrawable
import android.hardware.display.DisplayManager
import android.os.Build
import android.view.Display
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.view.WindowInsets
import android.view.WindowManager
import android.view.animation.DecelerateInterpolator
import android.widget.FrameLayout
import android.widget.ImageView
import dev.hole.app.config.ThemeMode
import dev.hole.app.config.ThemePalette
import kotlin.math.roundToInt

/** Owned only by the service, so leaving the Activity does not remove the window. */
internal class FloatingBallWindow(
    private val context: Context,
    private val preferences: FloatingBallPreferences,
    startRequested: (() -> Unit)? = null,
    stopRequested: (() -> Unit)? = null,
    detailsRequested: (() -> Unit)? = null,
) : AutoCloseable {
    private val windowContext = if (Build.VERSION.SDK_INT >= 30) {
        val display = context.getSystemService(DisplayManager::class.java).getDisplay(Display.DEFAULT_DISPLAY)
        context.createDisplayContext(display).createWindowContext(WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY, null)
    } else context
    private val manager = windowContext.getSystemService(WindowManager::class.java)
    private val touchSlop = ViewConfiguration.get(windowContext).scaledTouchSlop
    private val gapPx = (8 * windowContext.resources.displayMetrics.density).roundToInt().coerceAtLeast(1)
    private val shadowInset = dp(12)
    private val onStartRequested = startRequested ?: { openMainActivity(requestStart = true) }
    private val onStopRequested = stopRequested ?: { EngineService.stopRun(context) }
    private val onDetailsRequested = detailsRequested ?: { openMainActivity(openDetails = true) }
    private val root = OverlayRoot(windowContext, { closePanel() }) { expanded }
    private val panelRoot = FrameLayout(windowContext).apply {
        clipChildren = false
        clipToPadding = false
        setPadding(shadowInset, shadowInset, shadowInset, shadowInset)
        setOnClickListener { closePanel() }
        importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO
    }
    private val panel = FloatingBallSummaryPanel(
        windowContext,
        onStart = { closePanel(); onStartRequested() },
        onStop = { closePanel(); onStopRequested() },
        onOpenDetails = { closePanel(); onDetailsRequested() },
    )
    private val icon = ImageView(windowContext)
    private var panelLayout: WindowManager.LayoutParams? = null
    private var ballSizePx = 0
    private var layout: WindowManager.LayoutParams? = null
    private var downX = 0f
    private var downY = 0f
    private var initialX = 0
    private var initialY = 0
    private var dragging = false
    private var expanded = false
    private var lastSnapshot = FloatingBallStateStore.snapshot.value

    var view: View? = null
        private set

    init {
        root.clipChildren = false
        root.clipToPadding = false
        root.isClickable = true
        root.setOnClickListener { togglePanel() }
        panelRoot.addView(panel, FrameLayout.LayoutParams(
            FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT,
        ))
        root.addView(icon)
        icon.apply {
            setImageResource(R.drawable.ic_launcher)
            contentDescription = "hole 悬浮球，点击展开状态面板，拖动调整位置"
            background = GradientDrawable().apply {
                shape = GradientDrawable.OVAL
                setColor(Color.WHITE)
            }
            clipToOutline = true
            setOnClickListener { togglePanel() }
            setOnTouchListener { target, event -> onBallTouch(target, event) }
        }
    }

    fun updateSnapshot(snapshot: dev.hole.corebridge.CoreSnapshot) {
        lastSnapshot = snapshot
        if (expanded) {
            panel.update(snapshot)
            positionPanel()
        }
    }

    fun updateAppearance(mode: ThemeMode, dynamic: Boolean, palette: ThemePalette) {
        panel.updateAppearance(mode, dynamic, palette)
        if (expanded) positionPanel()
    }

    fun show() {
        val oldPosition = if (view != null) currentBallPosition() else null
        ballSizePx = (preferences.sizeDp() * windowContext.resources.displayMetrics.density).roundToInt()
        if (layout == null) layout = windowParams("hole 悬浮球", watchOutside = true)
        panel.update(lastSnapshot)
        positionBall(oldPosition ?: savedBallPosition())
        if (view == null) {
            manager.addView(root, requireNotNull(layout))
            view = root
        } else {
            updateWindowLayout()
        }
        if (expanded) positionPanel()
    }

    private fun onBallTouch(target: View, event: MotionEvent): Boolean {
        when (event.actionMasked) {
            MotionEvent.ACTION_DOWN -> {
                downX = event.rawX
                downY = event.rawY
                val position = currentBallPosition()
                initialX = position.x
                initialY = position.y
                dragging = false
                return true
            }
            MotionEvent.ACTION_MOVE -> {
                val dx = event.rawX - downX
                val dy = event.rawY - downY
                if (!dragging && dx * dx + dy * dy > touchSlop * touchSlop) {
                    dragging = true
                    closePanel(animate = false)
                }
                if (dragging) {
                    positionBall(
                        Point(
                            initialX + dx.roundToInt(),
                            initialY + dy.roundToInt(),
                        ),
                    )
                    updateWindowLayout()
                }
                return true
            }
            MotionEvent.ACTION_UP -> {
                if (dragging) {
                    savePosition(currentBallPosition())
                } else {
                    target.performClick()
                }
                return true
            }
            MotionEvent.ACTION_CANCEL -> {
                if (dragging) savePosition(currentBallPosition())
                return true
            }
            else -> return false
        }
    }

    private fun togglePanel() {
        if (expanded) closePanel() else openPanel()
    }

    private fun openPanel() {
        if (view == null) return
        panel.update(lastSnapshot)
        val bounds = measurePanel() ?: return
        panel.animate().cancel()
        val animate = ValueAnimator.areAnimatorsEnabled()
        if (panelLayout == null) {
            panel.alpha = if (animate) 0f else 1f
            panel.scaleX = if (animate) .90f else 1f
            panel.scaleY = panel.scaleX
        }
        panel.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_AUTO
        if (!placePanel(bounds)) {
            removePanel()
            return
        }
        expanded = true
        FloatingBallStateStore.setPanelExpanded(true)
        panel.animate().alpha(1f).scaleX(1f).scaleY(1f).setDuration(if (animate) 220L else 0L)
            .setInterpolator(DecelerateInterpolator()).start()
    }

    private fun closePanel(animate: Boolean = true) {
        if (!expanded && animate) return
        expanded = false
        FloatingBallStateStore.setPanelExpanded(false)
        panel.importantForAccessibility = View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS
        panel.animate().cancel()
        if (animate && panelLayout != null && ValueAnimator.areAnimatorsEnabled()) {
            panel.animate().alpha(0f).scaleX(.95f).scaleY(.95f).setDuration(150L)
                .withEndAction { if (!expanded) removePanel() }.start()
        } else removePanel()
    }

    private fun positionBall(position: Point) {
        val area = safeArea()
        val maxX = (area.right - area.left - ballSizePx).coerceAtLeast(0)
        val maxY = (area.bottom - area.top - ballSizePx).coerceAtLeast(0)
        val x = position.x.coerceIn(area.left, area.left + maxX)
        val y = position.y.coerceIn(area.top, area.top + maxY)
        val params = requireNotNull(layout)
        params.width = ballSizePx
        params.height = ballSizePx
        params.x = x
        params.y = y
        if (icon.layoutParams.width != ballSizePx) icon.layoutParams = FrameLayout.LayoutParams(ballSizePx, ballSizePx)
    }

    // The panel has its own surface. Resizing or moving it never relayouts the ball.
    private fun measurePanel(): PanelBounds? {
        val area = safeArea()
        val anchor = currentBallPosition()
        val leftRoom = anchor.x - area.left - gapPx
        val rightRoom = area.right - anchor.x - ballSizePx - gapPx
        val aboveRoom = anchor.y - area.top - gapPx
        val belowRoom = area.bottom - anchor.y - ballSizePx - gapPx
        val horizontalRoom = maxOf(leftRoom, rightRoom)
        val verticalRoom = maxOf(aboveRoom, belowRoom)
        val beside = horizontalRoom >= dp(232) + 2 * shadowInset ||
            (verticalRoom < dp(144) + 2 * shadowInset && horizontalRoom >= verticalRoom)
        val availableWidth = (if (beside) horizontalRoom else area.right - area.left) - 2 * shadowInset
        val availableHeight = (if (beside) area.bottom - area.top else verticalRoom) - 2 * shadowInset
        if (availableWidth <= 0 || availableHeight <= 0) return null
        val panelWidth = minOf(panel.preferredWidth(), availableWidth)
        panel.measure(
            View.MeasureSpec.makeMeasureSpec(panelWidth, View.MeasureSpec.EXACTLY),
            View.MeasureSpec.makeMeasureSpec(availableHeight, View.MeasureSpec.AT_MOST),
        )
        val width = panelWidth + 2 * shadowInset
        val height = panel.measuredHeight + 2 * shadowInset
        val x: Int
        val y: Int
        if (beside) {
            x = if (rightRoom >= leftRoom) anchor.x + ballSizePx + gapPx else anchor.x - gapPx - width
            y = (anchor.y + (ballSizePx - height) / 2).coerceIn(area.top, area.bottom - height)
        } else {
            x = (anchor.x + (ballSizePx - width) / 2).coerceIn(area.left, area.right - width)
            y = if (belowRoom >= aboveRoom) anchor.y + ballSizePx + gapPx else anchor.y - gapPx - height
        }
        panel.pivotX = (anchor.x + ballSizePx / 2f - x - shadowInset).coerceIn(0f, panelWidth.toFloat())
        panel.pivotY = (anchor.y + ballSizePx / 2f - y - shadowInset).coerceIn(0f, panel.measuredHeight.toFloat())
        return PanelBounds(x, y, width, height)
    }

    private fun positionPanel() {
        val bounds = measurePanel()
        if (bounds == null || !placePanel(bounds)) closePanel(animate = false)
    }

    private fun placePanel(bounds: PanelBounds): Boolean {
        val current = panelLayout
        if (current != null && current.x == bounds.x && current.y == bounds.y &&
            current.width == bounds.width && current.height == bounds.height
        ) return true

        val params = (current ?: windowParams("hole 状态面板")).apply {
            x = bounds.x
            y = bounds.y
            width = bounds.width
            height = bounds.height
        }
        return runCatching {
            if (current == null) manager.addView(panelRoot, params) else manager.updateViewLayout(panelRoot, params)
            panelLayout = params
        }.isSuccess
    }

    private fun removePanel() {
        if (panelLayout != null) runCatching { manager.removeViewImmediate(panelRoot) }
        panelLayout = null
    }

    private fun windowParams(name: String, watchOutside: Boolean = false) = WindowManager.LayoutParams(
        ballSizePx, ballSizePx, WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY,
        WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE or WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL or
            WindowManager.LayoutParams.FLAG_HARDWARE_ACCELERATED or WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN or
            (if (watchOutside) WindowManager.LayoutParams.FLAG_WATCH_OUTSIDE_TOUCH else 0),
        PixelFormat.TRANSLUCENT,
    ).apply {
        @Suppress("RtlHardcoded")
        gravity = Gravity.TOP or Gravity.LEFT
        if (Build.VERSION.SDK_INT >= 30) setFitInsetsTypes(0)
        title = name
        windowAnimations = 0
    }

    private fun currentBallPosition(): Point = layout?.let { Point(it.x, it.y) } ?: savedBallPosition()

    private fun savedBallPosition(): Point {
        val area = safeArea()
        val maxX = (area.right - area.left - ballSizePx).coerceAtLeast(0)
        val maxY = (area.bottom - area.top - ballSizePx).coerceAtLeast(0)
        val position = preferences.position()
        return Point(
            area.left + (maxX * position.first).roundToInt(),
            area.top + (maxY * position.second).roundToInt(),
        )
    }

    private fun savePosition(position: Point) {
        val area = safeArea()
        val maxX = (area.right - area.left - ballSizePx).coerceAtLeast(0)
        val maxY = (area.bottom - area.top - ballSizePx).coerceAtLeast(0)
        preferences.setPosition(
            if (maxX > 0) (position.x - area.left).coerceIn(0, maxX).toFloat() / maxX else 0f,
            if (maxY > 0) (position.y - area.top).coerceIn(0, maxY).toFloat() / maxY else 0f,
        )
    }

    private fun updateWindowLayout() {
        val current = view ?: return
        runCatching { manager.updateViewLayout(current, requireNotNull(layout)) }
    }

    @Suppress("DEPRECATION")
    private fun safeArea(): ScreenArea {
        if (Build.VERSION.SDK_INT >= 30) {
            val metrics = manager.currentWindowMetrics
            val insets = metrics.windowInsets.getInsetsIgnoringVisibility(
                WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout(),
            )
            return ScreenArea(
                metrics.bounds.left + insets.left,
                metrics.bounds.top + insets.top,
                metrics.bounds.right - insets.right,
                metrics.bounds.bottom - insets.bottom,
            )
        }
        val size = Point().also { manager.defaultDisplay.getRealSize(it) }
        val statusBar = dimension("status_bar_height")
        val navigationBar = dimension("navigation_bar_height")
        return ScreenArea(0, statusBar, size.x, (size.y - navigationBar).coerceAtLeast(statusBar))
    }

    private fun dimension(name: String): Int {
        val resource = windowContext.resources.getIdentifier(name, "dimen", "android")
        return if (resource == 0) 0 else windowContext.resources.getDimensionPixelSize(resource)
    }

    private fun dp(value: Int): Int =
        (value * windowContext.resources.displayMetrics.density).roundToInt().coerceAtLeast(1)

    private fun openMainActivity(openDetails: Boolean = false, requestStart: Boolean = false) {
        context.startActivity(
            Intent(context, MainActivity::class.java)
                .putExtra("open_details", openDetails)
                .putExtra("request_start", requestStart)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_REORDER_TO_FRONT),
        )
    }

    override fun close() {
        closePanel(animate = false)
        view?.let { runCatching { manager.removeViewImmediate(it) } }
        view = null
        layout = null
    }

    private data class ScreenArea(val left: Int, val top: Int, val right: Int, val bottom: Int)
    private data class PanelBounds(val x: Int, val y: Int, val width: Int, val height: Int)

    private class OverlayRoot(
        context: Context,
        private val onOutside: () -> Unit,
        private val isExpanded: () -> Boolean,
    ) : FrameLayout(context) {
        override fun dispatchTouchEvent(event: MotionEvent): Boolean {
            if (event.actionMasked == MotionEvent.ACTION_OUTSIDE) {
                if (isExpanded()) onOutside()
                return true
            }
            return super.dispatchTouchEvent(event)
        }

        override fun onTouchEvent(event: MotionEvent): Boolean {
            if (event.actionMasked == MotionEvent.ACTION_DOWN && isExpanded()) onOutside()
            return true
        }
    }
}
