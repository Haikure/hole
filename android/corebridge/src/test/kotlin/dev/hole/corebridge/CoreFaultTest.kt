package dev.hole.corebridge

import kotlin.test.assertEquals
import kotlin.test.assertNull
import kotlin.test.assertTrue
import org.json.JSONObject
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [26])
class CoreFaultTest {
    private val fault = """{"code":"peer_auth_failed","message":"original diagnostic","title":"对端认证未通过","hint":"请核对房间密码","severity":"error","action":"settings"}"""

    @Test fun snapshotAndCommandFaultsPreserveAdviceAndRawDetails() {
        val snapshot = CoreSnapshot.fromJson("""{"api_version":1,"configured":true,"run_requested":true,"engine_state":"running","signal_state":"joined","session_protocol":1,"core_version":"fixture","error":$fault,"mappings":[{"id":"ssh","role":"consume","state":"error","error":$fault,"listener":{"error":$fault}}],"peer_transports":[{"error":$fault}]}""")
        val parsed = CoreFault.fromException(Exception(fault))!!
        assertEquals("original diagnostic", parsed.message)
        assertEquals("对端认证未通过\n请核对房间密码", parsed.description())
        assertEquals(parsed, snapshot.fault)
        assertEquals(parsed, snapshot.peers.single().fault)
        assertEquals(parsed, snapshot.mappings.single().fault)
        assertEquals(parsed, snapshot.mappings.single().listenerFault)
        assertEquals(parsed.message, snapshot.errorMessage)
    }

    @Test fun oldAndUnknownFaultsKeepTheirDiagnostics() {
        val old = CoreFault.fromJson(JSONObject("""{"code":"future_code","message":"future detail"}"""))!!
        assertEquals("future detail", old.description())
        assertTrue(old.hint.isEmpty())
        assertNull(CoreFault.fromException(Exception("plain failure")))
        assertNull(CoreFault.fromException(Exception("{}")))
    }
}
