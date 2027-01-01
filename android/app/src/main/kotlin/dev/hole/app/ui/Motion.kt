package dev.hole.app.ui

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.animateOffsetAsState
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import androidx.compose.ui.unit.LayoutDirection

@Composable
fun pressScale(source: MutableInteractionSource, pressedScale: Float = .95f): Float {
    val pressed by source.collectIsPressedAsState()
    val scale by animateFloatAsState(if (pressed) pressedScale else 1f, spring(dampingRatio = .68f, stiffness = 503.551f), label = "press feedback")
    return scale
}

@Composable
internal fun Modifier.trackPressDrag(
    enabled: Boolean,
    onPull: (Offset?) -> Unit,
    onHorizontalRelease: ((Boolean) -> Unit)? = null,
): Modifier {
    val pull by rememberUpdatedState(onPull)
    val release by rememberUpdatedState(onHorizontalRelease)
    val binary = onHorizontalRelease != null
    val rtl = LocalLayoutDirection.current == LayoutDirection.Rtl
    return pointerInput(enabled, binary, rtl) {
        if (!enabled) return@pointerInput
        awaitEachGesture {
            val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
            pull(Offset.Zero)
            var dragging = false
            var horizontal = false
            try {
                while (true) {
                    val event = awaitPointerEvent(PointerEventPass.Initial)
                    val change = event.changes.firstOrNull { it.id == down.id } ?: break
                    if (change.isConsumed || event.changes.size != 1) break
                    val offset = change.position - down.position
                    if (!change.pressed) {
                        if (dragging) change.consume()
                        if (dragging && horizontal && abs(offset.x) >= viewConfiguration.touchSlop * 1.5f) {
                            release?.invoke(if (rtl) offset.x < 0 else offset.x > 0)
                        }
                        break
                    }
                    if (!dragging && maxOf(abs(offset.x), abs(offset.y)) > viewConfiguration.touchSlop) {
                        horizontal = abs(offset.x) > abs(offset.y)
                        dragging = true
                    }
                    if (binary && dragging && horizontal) {
                        change.consume()
                    } else {
                        // Let the parent scroll or dismiss the row. For an unclaimed drag,
                        // the next up is consumed before the button can treat it as a tap.
                        val final = awaitPointerEvent(PointerEventPass.Final).changes.first { it.id == down.id }
                        if (final.isConsumed) break
                    }
                    pull(offset)
                }
            } finally {
                pull(null)
            }
        }
    }
}

@Composable
fun Modifier.pressDragFeedback(enabled: Boolean = true, onHorizontalRelease: ((Boolean) -> Unit)? = null): Modifier {
    val limit = with(LocalDensity.current) { 12.dp.toPx() }
    var offset by remember { mutableStateOf<Offset?>(null) }
    val delta = offset ?: Offset.Zero
    val position by animateOffsetAsState(
        Offset(rubberBand(delta.x, limit), rubberBand(delta.y, limit)),
        spring(dampingRatio = .82f, stiffness = 900f), label = "button drag feedback",
    )
    val scale by animateFloatAsState(
        if (offset != null) .975f else 1f,
        spring(dampingRatio = .72f, stiffness = 650f), label = "button press feedback",
    )
    return trackPressDrag(enabled, { offset = it }, onHorizontalRelease).graphicsLayer {
        translationX = position.x
        translationY = position.y
        scaleX = scale
        scaleY = scale
    }
}

@Composable
fun AnimatedMetric(value: String, modifier: Modifier = Modifier) {
    AnimatedContent(value, modifier, transitionSpec = {
        (fadeIn(tween(180)) + slideInVertically(tween(220)) { it / 3 }) togetherWith
            (fadeOut(tween(100)) + slideOutVertically(tween(180)) { -it / 3 })
    }, label = "metric update") { text ->
        Text(text, style = MaterialTheme.typography.headlineSmall.copy(fontFeatureSettings = "tnum"))
    }
}
