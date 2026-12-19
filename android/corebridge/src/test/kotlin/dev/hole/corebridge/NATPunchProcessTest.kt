package dev.hole.corebridge

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [26])
class NATPunchProcessTest {
    @Test fun retainsPreparationAndAllSixPunchRounds() {
        val rounds = JSONArray().apply {
            (0..6).forEach { put(JSONObject().put("round", it)) }
        }
        val json = JSONObject().put("attempts", JSONArray().put(JSONObject()
            .put("generation", "1").put("phase", "punch").put("rounds", rounds)))
        val process = NATPunchProcess.fromJson(json.toString())
        assertEquals((0..6).toList(), process.attempts.single().rounds.map { it.round })
    }
}
