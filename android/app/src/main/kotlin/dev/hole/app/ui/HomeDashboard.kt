package dev.hole.app.ui

import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowForward
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.vectorResource
import dev.hole.app.R
import androidx.compose.material.icons.rounded.Devices
import androidx.compose.material.icons.rounded.Router
import androidx.compose.material.icons.rounded.Watch
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.LayoutDirection
import dev.hole.corebridge.PeerSnapshot
import java.util.Locale
import kotlin.math.max

@Composable
internal fun HomeMetricPanel(
    telemetry: HomeTelemetrySnapshot,
    selectedPeer: PeerSnapshot?,
    hasOnlinePeer: Boolean,
    modifier: Modifier = Modifier,
) {
    val now = telemetry.sampledAtMillis
    val colors = MaterialTheme.colorScheme
    val downstream = secondarySeriesColor()
    val isLocal = selectedPeer == null
    val title = if (isLocal) "本机总带宽" else "${selectedPeer.peerId.ifBlank { "未命名设备" }} · 往返延迟"
    val activePeer = selectedPeer?.isOnline == true
    val rtt = selectedPeer?.rttMs?.toLongOrNull()?.takeIf { it > 0 }
    val rate = telemetry.currentRate ?: if (hasOnlinePeer) null else HomeTrafficRate(0.0, 0.0)
    val displayValue = when {
        isLocal -> rate?.let { formatHomeBandwidth(it.totalBytesPerSecond) } ?: "采样中"
        !activePeer -> peerStateLabel(requireNotNull(selectedPeer))
        rtt == null -> "等待测量"
        else -> "$rtt ms"
    }
    val downText = rate?.let { formatHomeBandwidth(it.receivedBytesPerSecond) } ?: "—"
    val upText = rate?.let { formatHomeBandwidth(it.sentBytesPerSecond) } ?: "—"

    HoleCard(modifier.fillMaxWidth(), containerColor = colors.surfaceContainerLow) {
        Column(
            Modifier.fillMaxWidth().padding(if (isWearUi()) 14.dp else 18.dp),
            verticalArrangement = Arrangement.spacedBy(if (isWearUi()) 8.dp else 11.dp),
        ) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(title, Modifier.weight(1f), style = MaterialTheme.typography.titleSmall, color = colors.onSurfaceVariant)
                Text(
                    if (isLocal) "最近 90 秒" else "最近 30 秒",
                    style = MaterialTheme.typography.labelSmall,
                    color = colors.onSurfaceVariant,
                )
            }
            AnimatedContent(
                targetState = selectedPeer?.let(::peerMetricKey) to displayValue,
                contentKey = { it.first },
                transitionSpec = {
                    (fadeIn(tween(180)) + slideInVertically(tween(220, easing = FastOutSlowInEasing)) { it / 4 }) togetherWith
                        (fadeOut(tween(120)) + slideOutVertically(tween(180)) { -it / 4 })
                },
                label = "home metric value",
            ) { (_, value) ->
                Text(
                    value,
                    style = MaterialTheme.typography.headlineMedium.copy(fontFeatureSettings = "tnum"),
                    color = if (!isLocal && activePeer && rtt != null) latencyColor(rtt) else colors.primary,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.testTag("home-metric-value"),
                )
            }
            if (isLocal) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                    Text("↓ 下行 $downText", style = MaterialTheme.typography.labelMedium, color = downstream)
                    Text("↑ 上行 $upText", style = MaterialTheme.typography.labelMedium, color = colors.primary)
                }
                HomeTrafficChart(telemetry.traffic, now, Modifier.fillMaxWidth().height(if (isWearUi()) 42.dp else 56.dp))
            } else {
                Text(
                    if (activePeer) peerPathLabel(requireNotNull(selectedPeer)) else peerPhaseLabel(requireNotNull(selectedPeer)),
                    style = MaterialTheme.typography.bodySmall,
                    color = colors.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                HomeLatencyChart(
                    telemetry.latency[peerMetricKey(requireNotNull(selectedPeer))].orEmpty(),
                    now,
                    Modifier.fillMaxWidth().height(if (isWearUi()) 42.dp else 56.dp),
                )
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text(if (isLocal) "每组 9 秒" else "每柱 3 秒", style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
                Text("现在", style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
            }
        }
    }
}

@Composable
private fun HomeTrafficChart(samples: List<HomeTrafficSample>, now: Long, modifier: Modifier = Modifier) {
    val buckets = remember(samples, now) { homeTrafficBuckets(samples, now) }
    val peak = buckets.maxOfOrNull { max(it.rate.sentBytesPerSecond, it.rate.receivedBytesPerSecond) } ?: 0.0
    val scale = niceChartCeiling(peak * 8, 1_000.0) / 8
    val colors = MaterialTheme.colorScheme
    val downstream = secondarySeriesColor()
    ChartPlot(formatHomeBandwidth(scale), "最近 90 秒本机上行、下行速率", modifier) {
        val cellWidth = size.width / buckets.size
        val barWidth = minOf(7.dp.toPx(), cellWidth * .22f)
        val gap = minOf(3.dp.toPx(), cellWidth * .09f)
        for ((index, bucket) in buckets.withIndex()) {
            if (bucket.coveredMillis == 0L) continue
            val centerX = cellWidth * (index + .5f)
            val downHeight = (bucket.rate.receivedBytesPerSecond / scale * size.height).toFloat().coerceAtLeast(1.dp.toPx())
            val upHeight = (bucket.rate.sentBytesPerSecond / scale * size.height).toFloat().coerceAtLeast(1.dp.toPx())
            val coverage = (bucket.coveredMillis / HomeTelemetrySampler.TRAFFIC_BUCKET_MILLIS.toDouble()).toFloat().coerceIn(.12f, 1f)
            drawRoundRect(
                downstream.copy(alpha = coverage),
                topLeft = Offset(centerX - gap / 2 - barWidth, size.height - downHeight),
                size = androidx.compose.ui.geometry.Size(barWidth, downHeight.coerceAtMost(size.height)),
                cornerRadius = androidx.compose.ui.geometry.CornerRadius(barWidth / 2),
            )
            drawRoundRect(
                colors.primary.copy(alpha = coverage),
                topLeft = Offset(centerX + gap / 2, size.height - upHeight),
                size = androidx.compose.ui.geometry.Size(barWidth, upHeight.coerceAtMost(size.height)),
                cornerRadius = androidx.compose.ui.geometry.CornerRadius(barWidth / 2),
            )
        }
    }
}

@Composable
private fun HomeLatencyChart(samples: List<HomeLatencySample>, now: Long, modifier: Modifier = Modifier) {
    val buckets = remember(samples, now) { homeLatencyBuckets(samples, now) }
    val maximum = buckets.filterNotNull().maxOrNull()?.toDouble() ?: 0.0
    val scale = niceChartCeiling(maximum, 50.0)
    val colors = MaterialTheme.colorScheme
    ChartPlot("${scale.toLong()} ms", "最近 30 秒线路往返延迟，缺少观测的时间段留空", modifier) {
        val cellWidth = size.width / buckets.size
        val barWidth = minOf(13.dp.toPx(), cellWidth * .48f)
        for ((index, rtt) in buckets.withIndex()) {
            rtt ?: continue
            val height = (rtt / scale * size.height).toFloat().coerceAtLeast(2.dp.toPx()).coerceAtMost(size.height)
            val color = when {
                rtt <= 100 -> colors.primary
                rtt < 200 -> Color(0xFFB07800)
                else -> colors.error
            }
            drawRoundRect(
                color,
                topLeft = Offset(cellWidth * (index + .5f) - barWidth / 2, size.height - height),
                size = androidx.compose.ui.geometry.Size(barWidth, height),
                cornerRadius = androidx.compose.ui.geometry.CornerRadius(barWidth / 2),
            )
        }
    }
}

@Composable
private fun ChartPlot(topLabel: String, description: String, modifier: Modifier, bars: DrawScope.() -> Unit) {
    val colors = MaterialTheme.colorScheme
    Row(modifier.semantics { contentDescription = description }, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Column(Modifier.fillMaxHeight(), verticalArrangement = Arrangement.SpaceBetween) {
            Text(topLabel, style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
            Text("0", style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
        }
        Canvas(Modifier.weight(1f).fillMaxHeight().padding(vertical = 4.dp)) {
            for (i in 0..2) {
                val y = (size.height - 1f) * i / 2f
                drawLine(colors.outlineVariant.copy(alpha = .55f), Offset(0f, y), Offset(size.width, y), 1.dp.toPx())
            }
            bars()
        }
    }
}

@Composable
private fun latencyColor(rttMillis: Long): Color = when {
    rttMillis <= 100 -> MaterialTheme.colorScheme.primary
    rttMillis < 200 -> Color(0xFFB07800)
    else -> MaterialTheme.colorScheme.error
}

private fun formatHomeBandwidth(bytesPerSecond: Double): String {
    val bitsPerSecond = max(0.0, bytesPerSecond) * 8.0
    return when {
        bitsPerSecond >= 1_000_000_000 -> String.format(Locale.getDefault(), "%.1f Gbps", bitsPerSecond / 1_000_000_000)
        bitsPerSecond >= 1_000_000 -> String.format(Locale.getDefault(), "%.1f Mbps", bitsPerSecond / 1_000_000)
        bitsPerSecond >= 1_000 -> String.format(Locale.getDefault(), "%.0f Kbps", bitsPerSecond / 1_000)
        else -> String.format(Locale.getDefault(), "%.0f bps", bitsPerSecond)
    }
}

@Composable
internal fun HomeConnectionGraph(
    peers: List<PeerSnapshot>,
    deviceName: String,
    selectedTransportKey: String?,
    peerRates: Map<String, HomeTrafficRate>,
    onSelectPeer: (String?) -> Unit,
    onOpenDetails: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val colors = MaterialTheme.colorScheme
    val relayColor = secondarySeriesColor()
    var expanded by rememberSaveable { mutableStateOf(false) }
    val limit = if (isWearUi()) 3 else 4
    val visiblePeers = if (expanded) peers else peers.take(limit)
    val density = LocalDensity.current
    val rowHeight = (if (isWearUi()) 52.dp else 58.dp) * maxOf(1f, density.fontScale)
    val hasTraffic = visiblePeers.any { (peerRates[peerMetricKey(it)]?.totalBytesPerSecond ?: 0.0) > 0 }
    val pulseState = if (hasTraffic) {
        val infinite = rememberInfiniteTransition(label = "connection route pulse")
        infinite.animateFloat(
            initialValue = 0f,
            targetValue = 1f,
            animationSpec = infiniteRepeatable(tween(1_800, easing = LinearEasing), RepeatMode.Restart),
            label = "connection route pulse position",
        )
    } else {
        remember { androidx.compose.runtime.mutableFloatStateOf(0f) }
    }
    val pulse by pulseState

    HoleCard(modifier.fillMaxWidth(), containerColor = colors.surfaceContainerLow) {
        Column(Modifier.fillMaxWidth().padding(if (isWearUi()) 12.dp else 16.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text("连接图", Modifier.weight(1f), style = MaterialTheme.typography.titleSmall)
                Text(
                    "${peers.size} 条线路",
                    style = MaterialTheme.typography.labelMedium,
                    color = colors.onSurfaceVariant,
                )
                Spacer(Modifier.width(6.dp))
                HoleIconButton(onOpenDetails, modifier = Modifier.size(32.dp)) {
                    Icon(Icons.AutoMirrored.Rounded.ArrowForward, contentDescription = "查看所有连接", modifier = Modifier.size(18.dp), tint = colors.primary)
                }
            }
            BoxWithConstraints(
                Modifier.fillMaxWidth().padding(top = 8.dp)
                    .height(maxOf(84.dp, rowHeight * visiblePeers.size + 8.dp))
                    .testTag("home-connection-graph"),
            ) {
                val topInset = with(density) { 4.dp.toPx() }
                val rowPixels = with(density) { rowHeight.toPx() }
                Canvas(Modifier.fillMaxSize()) {
                    fun fromStart(x: Float) = if (layoutDirection == LayoutDirection.Rtl) size.width - x else x
                    val localX = fromStart(30.dp.toPx())
                    val peerX = fromStart(99.dp.toPx())
                    val localY = size.height / 2f
                    for ((index, peer) in visiblePeers.withIndex()) {
                        val peerY = topInset + rowPixels * (index + .5f)
                        val start = Offset(localX, localY)
                        val end = Offset(peerX, peerY)
                        val bend = (localX + peerX) / 2f
                        val path = Path().apply {
                            moveTo(start.x, start.y)
                            cubicTo(bend, start.y, bend, end.y, end.x, end.y)
                        }
                        val selected = selectedTransportKey == peerMetricKey(peer)
                        val connected = peer.isOnline
                        val lineColor = when {
                            !connected -> colors.outlineVariant
                            peer.pathType in setOf("relay", "hole", "peer_relay") -> relayColor
                            else -> colors.primary
                        }
                        drawPath(
                            path,
                            lineColor.copy(alpha = if (selected) .9f else .54f),
                            style = Stroke(
                                width = (if (selected) 2.5.dp else 1.5.dp).toPx(),
                                pathEffect = if (connected) null else PathEffect.dashPathEffect(floatArrayOf(5.dp.toPx(), 4.dp.toPx())),
                            ),
                        )
                        fun packet(t: Float, lane: Float) {
                            val u = 1f - t
                            val x = u * u * u * start.x + 3 * u * t * bend + t * t * t * end.x
                            val y = (u * u * u + 3 * u * u * t) * start.y + (3 * u * t * t + t * t * t) * end.y
                            drawCircle(lineColor, 2.5.dp.toPx(), Offset(x, y + lane))
                        }
                        peerRates[peerMetricKey(peer)]?.let { rate ->
                            if (rate.sentBytesPerSecond > 0) packet(pulse, -2.dp.toPx())
                            if (rate.receivedBytesPerSecond > 0) packet(1f - pulse, 2.dp.toPx())
                        }
                    }
                    if (visiblePeers.isEmpty()) {
                        drawCircle(colors.primary.copy(alpha = .15f), radius = 27.dp.toPx(), center = Offset(localX, localY))
                    }
                }

                val localSelected = selectedTransportKey == null
                Surface(
                    selected = localSelected,
                    onClick = { onSelectPeer(null) },
                    modifier = Modifier.offset(x = 6.dp, y = (maxHeight / 2) - 24.dp)
                        .size(48.dp).pressDragFeedback().testTag("home-local-node"),
                    shape = CircleShape,
                    color = if (localSelected) colors.primaryContainer else colors.surfaceContainerHigh,
                    contentColor = if (localSelected) colors.onPrimaryContainer else colors.onSurfaceVariant,
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        Icon(if (isWearUi()) Icons.Rounded.Watch else ImageVector.vectorResource(R.drawable.ic_phone), contentDescription = "本机 $deviceName", modifier = Modifier.size(23.dp))
                    }
                }

                Column(Modifier.fillMaxWidth().padding(start = 76.dp, top = 4.dp)) {
                    visiblePeers.forEach { peer ->
                        val key = peerMetricKey(peer)
                        Surface(
                            selected = selectedTransportKey == key,
                            onClick = { onSelectPeer(key) },
                            modifier = Modifier.fillMaxWidth().height(rowHeight).pressDragFeedback().testTag("home-peer-${peer.transportId}"),
                            shape = RoundedCornerShape(18.dp),
                            color = if (selectedTransportKey == key) colors.primary.copy(alpha = .08f) else Color.Transparent,
                            contentColor = colors.onSurface,
                        ) {
                            Row(
                                Modifier.fillMaxWidth().padding(horizontal = 4.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(9.dp),
                            ) {
                                Box(
                                    Modifier.size(38.dp).clip(CircleShape)
                                        .background(if (selectedTransportKey == key) colors.primaryContainer else colors.surfaceContainerHigh),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Icon(peerIcon(peer), null, Modifier.size(20.dp), tint = colors.primary)
                                }
                                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                    Text(
                                        peer.peerId.ifBlank { "未命名设备" },
                                        style = MaterialTheme.typography.titleSmall,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        peerPathLabel(peer),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = colors.onSurfaceVariant,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                if (peer.isOnline) {
                                    Text(
                                        peer.rttMs.toLongOrNull()?.takeIf { it > 0 }?.let { "$it ms" } ?: "—",
                                        style = MaterialTheme.typography.labelMedium.copy(fontWeight = FontWeight.SemiBold),
                                        color = colors.primary,
                                    )
                                } else {
                                    Text(peerStateLabel(peer), style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
                                }
                            }
                        }
                    }
                    if (visiblePeers.isEmpty()) {
                        Text(
                            "等待房间中的设备加入",
                            Modifier.padding(start = 45.dp, top = 26.dp),
                            style = MaterialTheme.typography.bodyMedium,
                            color = colors.onSurfaceVariant,
                        )
                    }
                }
            }
            if (peers.size > limit) HoleTextButton(
                if (expanded) "收起线路" else "展开其余 ${peers.size - limit} 条线路",
                onClick = { expanded = !expanded },
                onHorizontalRelease = { expanded = it },
            )
            Row(
                Modifier.fillMaxWidth().padding(top = 2.dp),
                horizontalArrangement = Arrangement.spacedBy(12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                HomeRouteLegend(colors.primary, "直连")
                HomeRouteLegend(relayColor, "中继")
                Spacer(Modifier.weight(1f))
                if (peers.isNotEmpty()) Text(if (selectedTransportKey == null) "点设备查看延迟" else "点本机查看带宽",
                    style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
            }
        }
    }
}

@Composable
private fun secondarySeriesColor(): Color {
    val scheme = MaterialTheme.colorScheme
    val greenAccent = scheme.primary.green > scheme.primary.blue && scheme.primary.green > scheme.primary.red
    val dark = scheme.surface.luminance() < .4f
    return when {
        greenAccent && dark -> Color(0xFFC4BAFF)
        greenAccent -> Color(0xFF6556A2)
        dark -> Color(0xFF7DD5C4)
        else -> Color(0xFF16766F)
    }
}

@Composable
private fun HomeRouteLegend(color: Color, text: String) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        Box(Modifier.size(7.dp).background(color, CircleShape))
        Text(text, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun peerIcon(peer: PeerSnapshot) = when (peer.platform) {
    "desktop" -> ImageVector.vectorResource(R.drawable.ic_desktop)
    "phone" -> ImageVector.vectorResource(R.drawable.ic_phone)
    "wear" -> Icons.Rounded.Watch
    "cli", "minecraft" -> ImageVector.vectorResource(R.drawable.ic_services)
    else -> if (isFixedPeer(peer)) Icons.Rounded.Router else Icons.Rounded.Devices
}
