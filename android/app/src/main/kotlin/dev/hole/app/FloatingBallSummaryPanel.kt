package dev.hole.app

import android.animation.ValueAnimator
import android.content.Context
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.Typeface
import android.graphics.drawable.GradientDrawable
import android.graphics.drawable.RippleDrawable
import android.text.TextUtils
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.ViewConfiguration
import android.widget.Button
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import dev.hole.app.config.ThemeMode
import dev.hole.app.config.ThemePalette
import dev.hole.app.ui.HolePanelRadius
import dev.hole.app.ui.engineLabel
import dev.hole.app.ui.formatBytes
import dev.hole.app.ui.holeColorScheme
import dev.hole.app.ui.isFixedPeer
import dev.hole.app.ui.latencyColor
import dev.hole.app.ui.panelHighlight
import dev.hole.app.ui.peerPathLabel
import dev.hole.app.ui.rubberBand
import dev.hole.app.ui.signalLabel
import dev.hole.corebridge.CoreSnapshot
import dev.hole.corebridge.PeerSnapshot
import kotlin.math.abs
import kotlin.math.roundToInt

/** Native overlay views share the in-app Material colors and panel shape. */
internal class FloatingBallSummaryPanel(
    context: Context,
    private val onStart: () -> Unit,
    private val onStop: () -> Unit,
    onOpenDetails: () -> Unit,
) : ScrollView(context) {
    private val density get() = resources.displayMetrics.density
    private val content = column()
    private val title = label(23f, strong = true).apply { text = "hole"; accessibilityHeading() }
    private val status = label(12f, strong = true).apply { setPadding(dp(10), dp(6), dp(10), dp(6)) }
    private val signal = label(14f)
    private val metricLabels = listOf("可用服务", "TCP / UDP 会话", "累计上行", "累计下行").map { title ->
        label(12f).apply { text = title }
    }
    private val metricValues = List(metricLabels.size) { label(15f, strong = true) }
    private val metricCards = metricValues.indices.map { index ->
        column().apply {
            setPadding(dp(11), dp(8), dp(11), dp(8))
            addView(metricLabels[index])
            addView(metricValues[index])
        }
    }
    private val peerHeading = label(13f, strong = true).apply { text = "设备连接"; accessibilityHeading() }
    private val peerNames = List(2) { label(14f, strong = true).apply { ellipsize = TextUtils.TruncateAt.END; maxLines = 1 } }
    private val peerPaths = List(2) { label(12f) }
    private val peerLatencies = List(2) { label(13f, strong = true) }
    private val peerRows = peerNames.indices.map { index ->
        row().apply {
            minimumHeight = dp(45)
            addView(column().apply { addView(peerNames[index]); addView(peerPaths[index]) }, weighted())
            addView(peerLatencies[index])
        }
    }
    private val morePeers = label(12f)
    private val runButton = actionButton("floating-run-action", onClick = { requestRun(!snapshot.runRequested) }, onSwipe = ::requestRun)
    private val detailsButton = actionButton("floating-details-action", onClick = onOpenDetails).apply {
        text = "连接详情"
        contentDescription = "打开详情"
    }
    private var snapshot = CoreSnapshot()
    private var themeMode = ThemeMode.SYSTEM
    private var dynamicColor = true
    private var palette = ThemePalette.BLUE
    private var dark = isDarkTheme()

    init {
        isFillViewport = false
        isVerticalScrollBarEnabled = false
        clipToOutline = true
        elevation = dp(6).toFloat()
        content.setPadding(dp(18), dp(16), dp(18), dp(16))
        addView(content, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT))
        content.addView(row().apply {
            addView(title, weighted(dp(8)))
            addView(status)
        })
        content.addView(signal, stacked(4))
        for (pair in metricCards.chunked(2)) {
            content.addView(row().apply {
                gravity = Gravity.TOP
                addView(pair[0], weighted(dp(8)))
                addView(pair[1], weighted())
            }, stacked(if (pair[0] == metricCards[0]) 14 else 8))
        }
        content.addView(peerHeading, stacked(14))
        peerRows.forEach { content.addView(it, stacked(3)) }
        content.addView(morePeers, stacked(3))
        content.addView(row().apply {
            addView(runButton, weighted(dp(8)))
            addView(detailsButton, weighted())
        }, stacked(14))
        applyColors()
        update(snapshot)
    }

    override fun onMeasure(widthMeasureSpec: Int, heightMeasureSpec: Int) {
        val screenCap = (resources.displayMetrics.heightPixels * .78f).toInt()
        val availableHeight = if (MeasureSpec.getMode(heightMeasureSpec) == MeasureSpec.UNSPECIFIED) screenCap
            else minOf(screenCap, MeasureSpec.getSize(heightMeasureSpec))
        super.onMeasure(widthMeasureSpec, MeasureSpec.makeMeasureSpec(availableHeight, MeasureSpec.AT_MOST))
    }

    fun preferredWidth(): Int = dp(308)

    fun updateAppearance(mode: ThemeMode, dynamic: Boolean, themePalette: ThemePalette) {
        themeMode = mode
        dynamicColor = dynamic
        palette = themePalette
        applyColors()
    }

    fun update(next: CoreSnapshot) {
        if (isDarkTheme() != dark) applyColors()
        snapshot = next
        status.setLabel(engineLabel(next))
        signal.setLabel(if (next.runRequested) "${signalLabel(next.signalState)} · ${next.peers.size} 条线路" else "转发服务未启动")
        metricValues[0].setLabel(next.mappings.count { it.state == "active" }.toString())
        metricValues[1].setLabel("${next.tcpSessions} / ${next.udpSessions}")
        metricValues[2].setLabel(formatBytes(next.peers.sumOf { it.bytesSent.toLongOrNull() ?: 0L }.toString()))
        metricValues[3].setLabel(formatBytes(next.peers.sumOf { it.bytesReceived.toLongOrNull() ?: 0L }.toString()))

        val activePeers = floatingBallActivePeers(next)
        peerHeading.visibility = if (activePeers.isEmpty()) GONE else VISIBLE
        peerRows.forEachIndexed { index, row ->
            val peer = activePeers.getOrNull(index)
            row.visibility = if (peer == null) GONE else VISIBLE
            if (peer != null) {
                peerNames[index].setLabel(peer.peerId.ifBlank { "未命名设备" })
                peerPaths[index].setLabel(floatingBallPathLabel(peer))
                peerLatencies[index].setLabel(floatingBallRttLabel(peer))
                peerLatencies[index].setTextColor(latencyColor(peer.rttMs.toLongOrNull(), dark, Color(signal.currentTextColor)).toArgb())
            }
        }
        val remaining = next.peers.size - activePeers.size
        morePeers.visibility = if (activePeers.isNotEmpty() && remaining > 0) VISIBLE else GONE
        if (remaining > 0) morePeers.setLabel("还有 $remaining 台设备")

        val runLabel = if (next.runRequested) "停止转发" else "启动转发"
        if (runButton.text.toString() != runLabel) {
            runButton.text = runLabel
            runButton.contentDescription = runLabel
            setActionIcon(runButton, if (next.runRequested) R.drawable.ic_stop else R.drawable.ic_play_arrow)
        }
    }

    private fun applyColors() {
        dark = isDarkTheme()
        val colors = holeColorScheme(context, dark, dynamicColor, palette)
        background = GradientDrawable(GradientDrawable.Orientation.TL_BR, intArrayOf(
            panelHighlight(colors.surfaceContainerLow, dark).toArgb(),
            colors.surfaceContainerLow.toArgb(),
        )).apply { cornerRadius = HolePanelRadius.value * density }
        title.setTextColor(colors.onSurface.toArgb())
        status.setTextColor(colors.onPrimaryContainer.toArgb())
        status.background = roundBackground(colors.primaryContainer, radius = 20)
        val secondaryLabels = listOf(signal, peerHeading, morePeers) + metricLabels + peerPaths
        secondaryLabels.forEach { it.setTextColor(colors.onSurfaceVariant.toArgb()) }
        (metricValues + peerNames).forEach { it.setTextColor(colors.onSurface.toArgb()) }
        metricCards.forEach { it.background = roundBackground(colors.surfaceContainerHigh, radius = 16) }
        floatingBallActivePeers(snapshot).forEachIndexed { index, peer ->
            peerLatencies[index].setTextColor(latencyColor(peer.rttMs.toLongOrNull(), dark, colors.onSurfaceVariant).toArgb())
        }
        setActionColors(runButton, colors.primary, colors.onPrimary)
        setActionColors(detailsButton, colors.secondaryContainer, colors.onSecondaryContainer)
        setActionIcon(detailsButton, R.drawable.ic_open_in_new)
    }

    private fun setActionColors(button: Button, fill: Color, ink: Color) {
        button.setTextColor(ink.toArgb())
        button.compoundDrawableTintList = ColorStateList.valueOf(ink.toArgb())
        button.background = RippleDrawable(
            ColorStateList.valueOf(ink.copy(alpha = .14f).toArgb()),
            roundBackground(fill, radius = 24), null,
        )
    }

    private fun setActionIcon(button: Button, icon: Int) {
        val drawable = context.getDrawable(icon)?.mutate()
        drawable?.setBounds(0, 0, dp(18), dp(18))
        button.setCompoundDrawablesRelative(drawable, null, null, null)
    }

    private fun requestRun(wantOn: Boolean) {
        if (wantOn != snapshot.runRequested) {
            if (wantOn) onStart() else onStop()
        }
    }

    private fun actionButton(tagValue: String, onClick: () -> Unit, onSwipe: ((Boolean) -> Unit)? = null): Button {
        val slop = ViewConfiguration.get(context).scaledTouchSlop
        var downX = 0f
        var downY = 0f
        var dragging = false
        var scrolled = false
        return Button(context).apply {
            tag = tagValue
            isAllCaps = false
            isFocusable = true
            gravity = Gravity.CENTER
            stateListAnimator = null
            backgroundTintList = null
            minWidth = 0
            minimumWidth = 0
            minimumHeight = dp(48)
            textSize = 13f
            typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
            includeFontPadding = false
            setPadding(dp(10), dp(8), dp(10), dp(8))
            compoundDrawablePadding = dp(4)
            setOnClickListener { onClick() }
            setOnTouchListener { view, event ->
                when (event.actionMasked) {
                    MotionEvent.ACTION_DOWN -> {
                        downX = event.rawX
                        downY = event.rawY
                        dragging = false
                        scrolled = false
                        view.animate().cancel()
                        view.isPressed = true
                        if (ValueAnimator.areAnimatorsEnabled()) {
                            view.scaleX = .975f
                            view.scaleY = .975f
                        }
                    }
                    MotionEvent.ACTION_MOVE -> {
                        val dx = event.rawX - downX
                        val dy = event.rawY - downY
                        if (!dragging && !scrolled && maxOf(abs(dx), abs(dy)) > slop) {
                            dragging = abs(dx) > abs(dy)
                            scrolled = !dragging
                        }
                        if (dragging) {
                            view.parent.requestDisallowInterceptTouchEvent(true)
                            if (ValueAnimator.areAnimatorsEnabled()) view.translationX = rubberBand(dx, dp(10).toFloat())
                        }
                    }
                    MotionEvent.ACTION_UP, MotionEvent.ACTION_CANCEL -> {
                        view.isPressed = false
                        view.parent.requestDisallowInterceptTouchEvent(false)
                        view.animate().translationX(0f).scaleX(1f).scaleY(1f).setDuration(170).start()
                        if (event.actionMasked == MotionEvent.ACTION_UP && !scrolled) {
                            val dx = event.rawX - downX
                            if (!dragging && abs(dx) < slop && abs(event.rawY - downY) < slop) view.performClick()
                            if (dragging && abs(dx) >= dp(24)) {
                                val direction = if (view.layoutDirection == View.LAYOUT_DIRECTION_RTL) -dx else dx
                                onSwipe?.invoke(direction > 0)
                            }
                        }
                    }
                }
                true
            }
        }
    }

    private fun TextView.setLabel(value: String) {
        if (text.toString() != value) text = value
    }

    private fun TextView.accessibilityHeading() {
        if (android.os.Build.VERSION.SDK_INT >= 28) isAccessibilityHeading = true
    }

    private fun column() = LinearLayout(context).apply { orientation = LinearLayout.VERTICAL }
    private fun row() = LinearLayout(context).apply {
        orientation = LinearLayout.HORIZONTAL
        gravity = Gravity.CENTER_VERTICAL
    }

    private fun label(size: Float, strong: Boolean = false) = TextView(context).apply {
        textSize = size
        includeFontPadding = false
        if (strong) typeface = Typeface.create("sans-serif-medium", Typeface.NORMAL)
    }

    private fun weighted(end: Int = 0) = LinearLayout.LayoutParams(0, LayoutParams.WRAP_CONTENT, 1f).apply {
        marginEnd = dp(end)
    }

    private fun stacked(top: Int) = LinearLayout.LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.WRAP_CONTENT).apply {
        topMargin = dp(top)
    }

    private fun roundBackground(color: Color, radius: Int) = GradientDrawable().apply {
        setColor(color.toArgb())
        cornerRadius = dp(radius).toFloat()
    }

    private fun dp(value: Int): Int = (value * density).roundToInt()

    private fun isDarkTheme(): Boolean = when (themeMode) {
        ThemeMode.LIGHT -> false
        ThemeMode.DARK -> true
        ThemeMode.SYSTEM -> resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
    }

}

internal fun activePeerCount(snapshot: CoreSnapshot): Int = snapshot.peers.count {
    it.state in FLOATING_BALL_ACTIVE_STATES
}

internal fun floatingBallActivePeers(snapshot: CoreSnapshot): List<PeerSnapshot> =
    snapshot.peers.filter { it.state in FLOATING_BALL_ACTIVE_STATES }.take(2)

internal fun floatingBallPathLabel(peer: PeerSnapshot): String = when {
    peer.pathType == "peer_relay" -> "节点中继"
    peer.pathType == "hole" -> "Hole 中继"
    peer.pathType == "relay" -> "TURN 中继"
    peer.pathType == "direct" || isFixedPeer(peer) -> {
        val family = peer.addressFamily.takeIf { it.isNotBlank() }?.let { " · " + it }.orEmpty()
        "直连" + family
    }
    else -> peerPathLabel(peer)
}

internal fun floatingBallRttLabel(peer: PeerSnapshot): String =
    peer.rttMs.toLongOrNull()?.takeIf { it > 0 }?.let { it.toString() + " ms" } ?: "—"

private val FLOATING_BALL_ACTIVE_STATES = setOf(
    "active", "switching", "connecting", "reconnecting", "waiting_credentials",
)
