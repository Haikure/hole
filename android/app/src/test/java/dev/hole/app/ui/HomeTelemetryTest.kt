package dev.hole.app.ui

import dev.hole.corebridge.PeerSnapshot
import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue
import org.junit.Test

class HomeTelemetryTest {
    @Test
    fun sumsCounterDeltasAcrossTransportsUsingTheObservedElapsedTime() {
        val sampler = HomeTelemetrySampler()
        val initial = listOf(
            peer("laptop", "one", sent = 1_000, received = 2_000),
            peer("nas", "two", sent = 4_000, received = 8_000),
        )
        assertTrue(sampler.update(initial, 1_000).traffic.isEmpty())

        val next = listOf(
            peer("laptop", "one", sent = 3_000, received = 5_000),
            peer("nas", "two", sent = 5_000, received = 11_000),
        )
        val sample = sampler.update(next, 3_000).traffic.single()
        assertEquals(1_500.0, sample.rate.sentBytesPerSecond)
        assertEquals(3_000.0, sample.rate.receivedBytesPerSecond)
        assertEquals(4_500.0, sample.rate.totalBytesPerSecond)
    }

    @Test
    fun counterResetAndNewGenerationOnlyRebaselineTheChangedTransport() {
        val sampler = HomeTelemetrySampler()
        sampler.update(listOf(peer("laptop", "one", sent = 500, received = 900)), 1_000)
        assertTrue(sampler.update(listOf(peer("laptop", "one", sent = 0, received = 20)), 2_500).traffic.isEmpty())
        assertTrue(sampler.update(listOf(peer("laptop", "one", sent = 10, received = 20).copy(generation = "2")), 4_000).traffic.isEmpty())

        val sample = sampler.update(listOf(peer("laptop", "one", sent = 310, received = 620).copy(generation = "2")), 5_500).traffic.single()
        assertEquals(200.0, sample.rate.sentBytesPerSecond)
        assertEquals(400.0, sample.rate.receivedBytesPerSecond)
    }

    @Test
    fun timeBucketsKeepGapsAndUseTheLatestLatencyObservation() {
        val traffic = homeTrafficBuckets(
            listOf(
                HomeTrafficSample(0, 3_000, HomeTrafficRate(100.0, 200.0)),
                HomeTrafficSample(3_000, 6_000, HomeTrafficRate(300.0, 400.0)),
            ),
            nowMillis = 90_000,
        )
        assertEquals(100.0, traffic[0].rate.sentBytesPerSecond)
        assertEquals(200.0, traffic[0].rate.receivedBytesPerSecond)
        assertEquals(300.0, traffic[1].rate.sentBytesPerSecond)
        assertEquals(0L, traffic[2].coveredMillis)

        val latency = homeLatencyBuckets(
            listOf(
                HomeLatencySample(500, 24),
                HomeLatencySample(1_500, 28),
                HomeLatencySample(12_000, 65),
            ),
            nowMillis = 30_000,
        )
        assertEquals(28L, latency[0])
        assertEquals(65L, latency[7])
        assertNull(latency[1])
    }

    @Test fun idleCountersProduceZeroAndUnobservedIntervalsLeaveAGap() {
        val sampler = HomeTelemetrySampler()
        val p = peer("desk", "quic", 750, 900)
        sampler.update(listOf(p), 1_000)
        assertEquals(0.0, sampler.update(listOf(p), 2_500).currentRate?.totalBytesPerSecond)
        val resumed = sampler.update(listOf(p.copy(bytesSent = "90000")), 35_000)
        assertNull(resumed.currentRate)
        assertEquals(1, resumed.traffic.size)
        assertEquals(0.0, sampler.update(emptyList(), 36_500).currentRate?.totalBytesPerSecond)
    }

    @Test fun partialBucketsWeightEachObservationByItsCoverage() {
        val buckets = homeTrafficBuckets(listOf(
            HomeTrafficSample(2_000, 4_000, HomeTrafficRate(100.0, 200.0)),
            HomeTrafficSample(4_000, 6_000, HomeTrafficRate(300.0, 600.0)),
        ), 90_000)
        assertEquals(1_000L, buckets[0].coveredMillis)
        assertEquals(3_000L, buckets[1].coveredMillis)
        assertEquals(HomeTrafficRate(700.0 / 3, 1400.0 / 3), buckets[1].rate)
    }

    @Test fun completedBarsSurviveLaterSamplesAndOnlyMoveAtWindowBoundaries() {
        val p = peer("desk", "one", 0, 0)
        val sampler = HomeTelemetrySampler()
        sampler.update(listOf(p.copy(rttMs = "24")), 1_000)
        sampler.update(listOf(p.copy(bytesSent = "400", rttMs = "28")), 5_000)
        val first = sampler.update(listOf(p.copy(bytesSent = "800", rttMs = "30")), 9_000)
        val later = sampler.update(listOf(p.copy(bytesSent = "9000000", rttMs = "250")), 10_000)
        assertEquals(homeTrafficBuckets(first.traffic, 9_000), homeTrafficBuckets(later.traffic, 10_000))
        val readings = later.latency.getValue(peerMetricKey(p))
        assertEquals(30L, homeLatencyBuckets(readings, 10_000).last())
        assertEquals(30L, homeLatencyBuckets(readings, 10_500).dropLast(1).last())
        assertEquals(250L, homeLatencyBuckets(readings, 10_500).last())
        assertEquals(homeTrafficBuckets(first.traffic, 9_000).last(), homeTrafficBuckets(later.traffic, 12_000).dropLast(1).last())
    }

    @Test fun chartScaleLeavesHeadroomAndHoldsThroughSmallPeakChanges() {
        val minimum = 10.0
        val initial = homeChartCeiling(36.0, minimum, previous = minimum)
        assertEquals(60.0, initial)
        assertEquals(initial, homeChartCeiling(48.0, minimum, initial))
        val raised = homeChartCeiling(49.0, minimum, initial)
        assertEquals(80.0, raised)
        assertEquals(raised, homeChartCeiling(48.0, minimum, raised))
        assertEquals(raised, homeChartCeiling(24.0, minimum, raised))
        assertEquals(40.0, homeChartCeiling(23.0, minimum, raised))
        assertEquals(minimum, homeChartCeiling(0.0, minimum, raised))
    }

    @Test fun chartScaleFitsPeaksAboveTheOldLimits() {
        assertEquals(600.0, homeChartCeiling(400.0, minimum = 10.0, previous = 10.0))
        val bytesPerKilobit = 1_000.0 / 8
        val bytesPerGigabit = 1_000_000_000.0 / 8
        assertEquals(4 * bytesPerGigabit, homeChartCeiling(2.5 * bytesPerGigabit, bytesPerKilobit, bytesPerKilobit))
    }

    private fun peer(peer: String, transport: String, sent: Long, received: Long) = PeerSnapshot(
        peerId = peer,
        transportId = transport,
        generation = "1",
        state = "active",
        bytesSent = sent.toString(),
        bytesReceived = received.toString(),
    )
}
