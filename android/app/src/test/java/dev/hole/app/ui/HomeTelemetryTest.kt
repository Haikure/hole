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
                HomeTrafficSample(0, 9_000, HomeTrafficRate(100.0, 200.0)),
                HomeTrafficSample(9_000, 18_000, HomeTrafficRate(300.0, 400.0)),
            ),
            nowMillis = 90_000,
        )
        assertEquals(100.0, traffic[0].rate.sentBytesPerSecond)
        assertEquals(200.0, traffic[0].rate.receivedBytesPerSecond)
        assertEquals(300.0, traffic[1].rate.sentBytesPerSecond)
        assertEquals(0L, traffic[2].coveredMillis)

        val latency = homeLatencyBuckets(
            listOf(
                HomeLatencySample(1_500, 24),
                HomeLatencySample(2_500, 28),
                HomeLatencySample(12_000, 65),
            ),
            nowMillis = 30_000,
        )
        assertEquals(28L, latency[0])
        assertEquals(65L, latency[3])
        assertNull(latency[1])
        assertEquals(500.0, niceChartCeiling(201.0, 200.0))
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
            HomeTrafficSample(7_000, 10_000, HomeTrafficRate(100.0, 200.0)),
            HomeTrafficSample(10_000, 13_000, HomeTrafficRate(300.0, 600.0)),
        ), 90_000)
        assertEquals(2_000L, buckets[0].coveredMillis)
        assertEquals(4_000L, buckets[1].coveredMillis)
        assertEquals(HomeTrafficRate(250.0, 500.0), buckets[1].rate)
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
