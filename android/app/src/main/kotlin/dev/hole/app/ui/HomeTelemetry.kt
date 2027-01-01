package dev.hole.app.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import dev.hole.corebridge.CoreSnapshot
import dev.hole.corebridge.PeerSnapshot

internal data class HomeTrafficRate(val sentBytesPerSecond: Double, val receivedBytesPerSecond: Double) {
    val totalBytesPerSecond: Double get() = sentBytesPerSecond + receivedBytesPerSecond
}

internal data class HomeTrafficSample(
    val startMillis: Long,
    val endMillis: Long,
    val rate: HomeTrafficRate,
)

internal data class HomeLatencySample(val atMillis: Long, val rttMillis: Long)

internal data class HomeTelemetrySnapshot(
    val sampledAtMillis: Long = 0,
    val traffic: List<HomeTrafficSample> = emptyList(),
    val latency: Map<String, List<HomeLatencySample>> = emptyMap(),
    val peerRates: Map<String, HomeTrafficRate> = emptyMap(),
    val currentRate: HomeTrafficRate? = null,
)

internal fun peerMetricKey(peer: PeerSnapshot): String =
    "${peer.peerId.length}:${peer.peerId}${peer.transportId.length}:${peer.transportId}/${peer.generation}"

internal val PeerSnapshot.isOnline: Boolean get() = state == "active" || state == "connected" || state == "switching"

private data class CounterSnapshot(
    val atMillis: Long,
    val counters: Map<String, Pair<Long, Long>>,
)

internal class HomeTelemetrySampler {
    private var previous: CounterSnapshot? = null
    private val traffic = ArrayDeque<HomeTrafficSample>()
    private val latency = mutableMapOf<String, ArrayDeque<HomeLatencySample>>()

    fun update(peers: List<PeerSnapshot>, nowMillis: Long): HomeTelemetrySnapshot {
        val active = peers.filter { it.isOnline }
        val counters = active.mapNotNull { peer ->
            val sent = peer.bytesSent.toLongOrNull()?.takeIf { it >= 0 } ?: return@mapNotNull null
            val received = peer.bytesReceived.toLongOrNull()?.takeIf { it >= 0 } ?: return@mapNotNull null
            peerMetricKey(peer) to (sent to received)
        }.toMap()

        val last = previous
        val peerRates = mutableMapOf<String, HomeTrafficRate>()
        val elapsed = nowMillis - (last?.atMillis ?: nowMillis)
        if (last != null && elapsed in 1..MAX_SAMPLE_MILLIS) {
            val seconds = elapsed / 1000.0
            for ((key, current) in counters) {
                val before = last.counters[key] ?: continue
                if (current.first < before.first || current.second < before.second) continue
                peerRates[key] = HomeTrafficRate((current.first - before.first) / seconds, (current.second - before.second) / seconds)
            }
        }
        val currentRate = when {
            active.isEmpty() -> HomeTrafficRate(0.0, 0.0)
            peerRates.isEmpty() -> null
            else -> HomeTrafficRate(peerRates.values.sumOf { it.sentBytesPerSecond }, peerRates.values.sumOf { it.receivedBytesPerSecond })
        }
        if (last != null && elapsed in 1..MAX_SAMPLE_MILLIS && currentRate != null &&
            (peerRates.isNotEmpty() || (active.isEmpty() && last.counters.isEmpty()))
        ) traffic.addLast(HomeTrafficSample(last.atMillis, nowMillis, currentRate))
        previous = CounterSnapshot(nowMillis, counters)

        for (peer in active) {
            val rtt = peer.rttMs.toLongOrNull()?.takeIf { it > 0 } ?: continue
            latency.getOrPut(peerMetricKey(peer)) { ArrayDeque() }.addLast(HomeLatencySample(nowMillis, rtt))
        }
        for (history in latency.values) {
            while (history.isNotEmpty() && nowMillis - history.first().atMillis > LATENCY_WINDOW_MILLIS + LATENCY_BUCKET_MILLIS) history.removeFirst()
        }
        while (traffic.isNotEmpty() && nowMillis - traffic.first().endMillis > TRAFFIC_WINDOW_MILLIS + TRAFFIC_BUCKET_MILLIS) {
            traffic.removeFirst()
        }
        latency.keys.retainAll(active.map(::peerMetricKey).toSet())

        return HomeTelemetrySnapshot(
            sampledAtMillis = nowMillis,
            traffic = traffic.toList(),
            latency = latency.mapValues { it.value.toList() },
            peerRates = peerRates,
            currentRate = currentRate,
        )
    }

    companion object {
        const val TRAFFIC_WINDOW_MILLIS = 90_000L
        const val TRAFFIC_BUCKET_COUNT = 30
        const val TRAFFIC_BUCKET_MILLIS = TRAFFIC_WINDOW_MILLIS / TRAFFIC_BUCKET_COUNT
        const val LATENCY_WINDOW_MILLIS = 30_000L
        const val LATENCY_BUCKET_COUNT = 20
        const val LATENCY_BUCKET_MILLIS = LATENCY_WINDOW_MILLIS / LATENCY_BUCKET_COUNT
        // A foreground read is scheduled every 1.5 s. A suspended reader leaves a gap.
        private const val MAX_SAMPLE_MILLIS = 5_000L
    }
}

@Composable
internal fun rememberHomeTelemetry(snapshot: CoreSnapshot): HomeTelemetrySnapshot {
    val at = snapshot.sampledAtMillis.takeIf { snapshot.runRequested }
    val sampler = remember(snapshot.startedAt, at != null) { HomeTelemetrySampler() }
    var telemetry by remember(sampler) { mutableStateOf(HomeTelemetrySnapshot()) }
    LaunchedEffect(sampler, at) {
        if (at != null) telemetry = sampler.update(snapshot.peers, at)
    }
    return telemetry
}

internal data class HomeTrafficBucket(val rate: HomeTrafficRate, val coveredMillis: Long)

internal fun homeTrafficBuckets(samples: List<HomeTrafficSample>, nowMillis: Long): List<HomeTrafficBucket> {
    val step = HomeTelemetrySampler.TRAFFIC_BUCKET_MILLIS
    val end = nowMillis / step * step
    val start = end - HomeTelemetrySampler.TRAFFIC_WINDOW_MILLIS
    return List(HomeTelemetrySampler.TRAFFIC_BUCKET_COUNT) { index ->
        val bucketStart = start + index * step
        val bucketEnd = bucketStart + step
        var sentIntegral = 0.0
        var receivedIntegral = 0.0
        var covered = 0L
        for (sample in samples) {
            val overlap = minOf(bucketEnd, sample.endMillis) - maxOf(bucketStart, sample.startMillis)
            if (overlap <= 0) continue
            sentIntegral += sample.rate.sentBytesPerSecond * overlap
            receivedIntegral += sample.rate.receivedBytesPerSecond * overlap
            covered += overlap
        }
        HomeTrafficBucket(
            rate = if (covered == 0L) HomeTrafficRate(0.0, 0.0) else HomeTrafficRate(sentIntegral / covered, receivedIntegral / covered),
            coveredMillis = covered,
        )
    }
}

internal fun homeLatencyBuckets(samples: List<HomeLatencySample>, nowMillis: Long): List<Long?> {
    val count = HomeTelemetrySampler.LATENCY_BUCKET_COUNT
    val step = HomeTelemetrySampler.LATENCY_BUCKET_MILLIS
    val end = nowMillis / step * step
    val start = end - HomeTelemetrySampler.LATENCY_WINDOW_MILLIS
    val values = MutableList<HomeLatencySample?>(count) { null }
    for (sample in samples) {
        if (sample.atMillis <= start || sample.atMillis > end) continue
        // A reading at the right edge completes this bucket, even as the window scrolls.
        val index = ((sample.atMillis - start - 1) / step).toInt()
        val before = values[index]
        if (before == null || sample.atMillis > before.atMillis) values[index] = sample
    }
    return values.map { it?.rttMillis }
}

private val chartScaleSteps = intArrayOf(1, 2, 4, 6, 8, 10)

internal fun homeChartCeiling(peak: Double, minimum: Double, previous: Double): Double {
    // Keep the scale through small fluctuations. After a change, leave room for the next peak.
    if (peak >= previous * .30 && peak <= previous * .80) return previous
    val target = peak / .70
    var decade = minimum
    while (decade * 10 < target) decade *= 10
    return decade * chartScaleSteps.first { decade * it >= target }
}
