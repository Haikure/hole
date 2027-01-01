package dev.hole.corebridge

import org.json.JSONObject

data class NATSnapshot(val status: String = "", val type: String = "unknown", val predictability: String = "unknown", val samples: Int = 0, val probedAt: String = "", val reason: String = "", val addressPool: Boolean = false) {
    val probedAtDisplay: String get() = formatNATTime(probedAt)
    fun description(local: Boolean = false): String {
        val state = mapOf("probing" to "探测中", "insufficient" to "信息不足", "expired" to "已过期", "not_applicable" to "IPv4 不适用")[status]
        if (status.isBlank()) return if (local) "信息不足" else "对端未上报"
        val kind = (mapOf("open" to "公网直连", "firewall" to "防火墙过滤", "full_cone" to "完全锥型", "restricted_cone" to "地址受限锥型", "port_restricted_cone" to "端口受限锥型", "symmetric" to "对称型", "endpoint_independent" to "端点无关映射", "address_pool" to "地址池")[type] ?: "未知") +
            if (addressPool && type != "address_pool") "（地址池）" else ""
        val pattern = mapOf("stable" to "映射稳定", "predictable_incremental" to "可预测（递增）", "predictable_decremental" to "可预测（递减）", "incremental" to "可能递增", "decremental" to "可能递减", "irregular" to "未观察到规律", "unverified" to "待验证")[predictability] ?: "可预测性未知"
        return listOfNotNull(state, kind, pattern).joinToString(" · ")
    }
    companion object {
        fun fromJson(j: JSONObject?) = if (j == null) NATSnapshot() else NATSnapshot(j.optString("status"), j.optString("type"), j.optString("predictability"), j.optInt("samples"), j.optString("probed_at"), j.optString("reason"), (j.optJSONArray("ip_evidence")?.length() ?: 0) > 1)
    }
}

data class MappingSnapshot(
    val id: String, val role: String, val protocol: String, val state: String,
    val endpoint: String = "", val peer: String = "", val path: String = "",
    val tcpSessions: Long = 0, val udpSessions: Long = 0,
    val tcpReadBytes: String = "0", val tcpWrittenBytes: String = "0",
    val readBytes: String = "0", val writtenBytes: String = "0", val replayBytes: String = "0",
    val error: String? = null,
    val profile: String = "",
    val fault: CoreFault? = null,
    val listenerFault: CoreFault? = null,
)

data class PeerSnapshot(
    val relayDevice: String = "", val relayEndpoint: String = "", val relayAccessAddress: String = "",
    val peerId: String = "", val transportId: String = "", val generation: String = "0",
    val profile: String = "", val state: String = "", val phase: String = "", val pendingPhase: String = "",
    val pathType: String = "", val addressFamily: String = "", val relayProtocol: String = "", val localRelayProtocol: String = "", val remoteRelayProtocol: String = "",
    val localAddress: String = "", val remoteAddress: String = "", val localType: String = "", val remoteType: String = "",
    val localCandidates: Int = 0, val remoteCandidates: Int = 0, val mappingCount: Int = 0, val activeChannels: Int = 0,
    val connectMs: String = "0", val rttMs: String = "0", val bytesSent: String = "0", val bytesReceived: String = "0",
    val droppedDatagrams: String = "0", val retryCount: String = "0", val relayState: String = "",
    val leaseUntil: String = "0", val turnExpiresAt: String = "0", val errorCode: String? = null, val errorMessage: String? = null,
    val relaySide: String = "", val relayPolicy: String = "",
    val relayOrder: List<String> = emptyList(), val peerRelayOrder: List<String> = emptyList(),
    val relayRound: Int = 0, val relayOrderFallback: Boolean = false,
    val fixedEndpoint: String = "", val listenerId: String = "", val dialerId: String = "",
    val localNAT: NATSnapshot = NATSnapshot(), val peerNAT: NATSnapshot = NATSnapshot(),
    val portMapping: PortMappingSnapshot = PortMappingSnapshot(),
    val sendLoss: SendLossSnapshot? = null,
    val receiveLoss: SendLossSnapshot? = null,
    val quicLoss: SendLossSnapshot? = null,
    val bandwidth: BandwidthSnapshot? = null,
    // Bounded structured round summaries, retained across relay fallback.
    val punchDiagnostics: List<String> = emptyList(),
    val fault: CoreFault? = null,
    val platform: String = "",
) {
    companion object {
        fun fromJson(j: JSONObject): PeerSnapshot = PeerSnapshot(
            punchDiagnostics = j.optJSONArray("punch_diagnostics")?.let { array ->
                (0 until minOf(array.length(), 6)).mapNotNull { array.optJSONObject(it)?.toString() }
            }.orEmpty(),
            localNAT = NATSnapshot.fromJson(j.optJSONObject("local_nat")), peerNAT = NATSnapshot.fromJson(j.optJSONObject("peer_nat")),
            portMapping = PortMappingSnapshot.fromJson(j.optJSONObject("port_mapping")),
            sendLoss = SendLossSnapshot.fromJson(j.optJSONObject("send_loss")),
            receiveLoss = SendLossSnapshot.fromJson(j.optJSONObject("receive_loss")),
            quicLoss = SendLossSnapshot.fromJson(j.optJSONObject("quic_loss")),
            bandwidth = BandwidthSnapshot.fromJson(j.optJSONObject("bandwidth")),
            relayDevice = j.optString("relay_device"), relayEndpoint = j.optString("relay_endpoint"), relayAccessAddress = j.optString("relay_access_address"),
            platform = j.optString("platform"), peerId = j.optString("peer_id"), transportId = j.optString("transport_id"), generation = j.optString("generation", "0"),
            profile = j.optString("profile"), state = j.optString("state"), phase = j.optString("phase"), pendingPhase = j.optString("pending_phase"),
            pathType = j.optString("path_type"), addressFamily = j.optString("address_family"), relayProtocol = j.optString("relay_protocol"), localRelayProtocol = j.optString("local_relay_protocol").ifBlank { j.optString("relay_protocol") }, remoteRelayProtocol = j.optString("remote_relay_protocol"),
            localAddress = j.optString("local_address"), remoteAddress = j.optString("remote_address"), localType = j.optString("local_type"), remoteType = j.optString("remote_type"),
            localCandidates = j.optInt("local_candidates"), remoteCandidates = j.optInt("remote_candidates"), mappingCount = j.optInt("mapping_count"), activeChannels = j.optInt("active_channels"),
            connectMs = j.optString("connect_ms", "0"), rttMs = j.optString("rtt_ms", "0"), bytesSent = j.optString("bytes_sent", "0"), bytesReceived = j.optString("bytes_received", "0"),
            droppedDatagrams = j.optString("dropped_datagrams", "0"), retryCount = j.optString("retry_count", "0"), relayState = j.optString("relay_state"),
            leaseUntil = j.optString("lease_until", "0"), turnExpiresAt = j.optString("turn_expires_at", "0"),
            errorCode = j.optJSONObject("error")?.optString("code"), errorMessage = j.optJSONObject("error")?.optString("message"),
            fault = CoreFault.fromJson(j.optJSONObject("error")),
            relaySide = j.optString("relay_side"), relayPolicy = j.optString("relay_policy"),
            relayOrder = j.optJSONArray("relay_order")?.let { array -> List(array.length()) { array.optString(it) } }.orEmpty(),
            peerRelayOrder = j.optJSONArray("peer_relay_order")?.let { array -> List(array.length()) { array.optString(it) } }.orEmpty(),
            relayRound = j.optInt("relay_round"), relayOrderFallback = j.optBoolean("relay_order_fallback"),
            fixedEndpoint = j.optString("fixed_endpoint"), listenerId = j.optString("listener_id"), dialerId = j.optString("dialer_id"),
        )
    }
}

data class NetworkSnapshot(
    val handle: String = "0", val transport: String = "none", val interfaceName: String = "",
    val addresses: List<String> = emptyList(), val dns: List<String> = emptyList(),
    val available: Boolean = false, val validated: Boolean = false, val metered: Boolean = false,
    val nat: NATSnapshot = NATSnapshot(),
)

data class VoiceMemberSnapshot(
    val deviceName: String = "", val voice: Boolean = false, val signalState: String = "",
    val transportState: String = "", val mediaState: String = "", val transportId: String = "",
    val transportGeneration: String = "0",
    val local: Boolean = false,
)

data class VoicePeerSnapshot(
    val peerId: String = "", val transportId: String = "", val generation: String = "0",
    val state: String = "", val path: String = "", val bitrate: Int = 0,
    val packetLoss: String = "0", val queueDepth: Int = 0, val queueDrops: String = "0",
    val datagramDrops: String = "0", val jitterDepth: Int = 0,
    val mediaState: String = "waiting", val sentFrames: String = "0", val receivedFrames: String = "0",
    val decodedFrames: String = "0", val concealedFrames: String = "0",
)

data class VoiceSnapshot(
    val enabled: Boolean = false, val muted: Boolean = false, val state: String = "disabled",
    val members: List<VoiceMemberSnapshot> = emptyList(), val peers: List<VoicePeerSnapshot> = emptyList(),
    val captureState: String = "waiting", val capturedFrames: String = "0", val mixedFrames: String = "0",
    val audioState: String = "stopped", val playbackFrames: String = "0", val audioError: String? = null,
    val audioRoute: String = "", val aecEnabled: Boolean = false, val nsEnabled: Boolean = false,
    val microphoneRoute: String = "",
)

data class CoreSnapshot(
    val natDiagnostic: NATDiagnostic = NATDiagnostic(),
    val nativeReady: Boolean = false,
    val configured: Boolean = false,
    val runRequested: Boolean = false,
    val engineState: String = "loading",
    val signalState: String = "disconnected",
    val apiVersion: Int = 0,
    val sessionProtocol: Int = 0,
    val coreVersion: String = "",
    val provideCount: Int = 0,
    val consumeCount: Int = 0,
    val errorCode: String? = null,
    val errorMessage: String? = null,
    val generation: String = "0",
    val transportGeneration: String = "0",
    val networkChanges: String = "0",
    val reconnects: String = "0",
    val eventsDropped: String = "0",
    val startedAt: String = "",
    val mappings: List<MappingSnapshot> = emptyList(),
    val network: NetworkSnapshot = NetworkSnapshot(),
    val transport: String = "ICE / 固定入口直连 / QUIC / hole",
    val liveConfiguration: Boolean = false,
    val networkBinding: Boolean = false,
    val peers: List<PeerSnapshot> = emptyList(),
    val voice: VoiceSnapshot = VoiceSnapshot(),
    val fault: CoreFault? = null,
    val sampledAtMillis: Long? = null,
) {
    val tcpSessions: Long get() = mappings.sumOf { it.tcpSessions }
    val udpSessions: Long get() = mappings.sumOf { it.udpSessions }
    companion object {
        fun fromJson(text: String): CoreSnapshot {
            val json = JSONObject(text)
            require(json.getInt("api_version") == 1) { "桥接 API 版本不匹配" }
            val mappings = json.getJSONArray("mappings")
            var provide = 0
            var consume = 0
            val details = mutableListOf<MappingSnapshot>()
            for (i in 0 until mappings.length()) {
                when (mappings.getJSONObject(i).getString("role")) {
                    "provide" -> provide++
                    "consume" -> consume++
                }
                val item = mappings.getJSONObject(i)
                details += MappingSnapshot(
                    id = item.getString("id"), role = item.getString("role"),
                    protocol = item.optString("protocol"), state = item.getString("state"),
                    endpoint = item.optString("endpoint"), peer = item.optString("peer"), path = item.optString("path"),
                    tcpSessions = item.optString("tcp_sessions", "0").toLongOrNull() ?: 0,
                    udpSessions = item.optString("udp_sessions", "0").toLongOrNull() ?: 0,
                    tcpReadBytes = item.optString("tcp_read_bytes", "0"),
                    tcpWrittenBytes = item.optString("tcp_written_bytes", "0"),
                    readBytes = item.optString("read_bytes", item.optString("tcp_read_bytes", "0")),
                    writtenBytes = item.optString("written_bytes", item.optString("tcp_written_bytes", "0")),
                    replayBytes = item.optString("replay_bytes", "0"),
                    error = item.optJSONObject("error")?.optString("message"),
                    fault = CoreFault.fromJson(item.optJSONObject("error")),
                    listenerFault = CoreFault.fromJson(item.optJSONObject("listener")?.optJSONObject("error")),
                    profile = item.optString("profile"),
                )
            }
            val error = json.optJSONObject("error")
            val network = json.optJSONObject("network") ?: JSONObject()
            val capabilities = json.optJSONObject("capabilities") ?: JSONObject()
            val voice = json.optJSONObject("voice") ?: JSONObject()
            fun strings(key: String): List<String> {
                val array = network.optJSONArray(key) ?: return emptyList()
                return (0 until array.length()).map { array.getString(it) }
            }
            return CoreSnapshot(
                natDiagnostic = NATDiagnostic.fromJson(json.optJSONObject("nat_diagnostic")),
                nativeReady = true,
                configured = json.getBoolean("configured"),
                runRequested = json.getBoolean("run_requested"),
                engineState = json.getString("engine_state"),
                signalState = json.getString("signal_state"),
                apiVersion = json.getInt("api_version"),
                sessionProtocol = json.getInt("session_protocol"),
                coreVersion = json.getString("core_version"),
                provideCount = provide,
                consumeCount = consume,
                errorCode = error?.optString("code"),
                errorMessage = error?.optString("message"),
                fault = CoreFault.fromJson(error),
                generation = json.optString("generation", "0"),
                transportGeneration = json.optString("transport_generation", "0"),
                networkChanges = json.optString("network_changes", "0"),
                reconnects = json.optString("reconnects", "0"),
                eventsDropped = json.optString("events_dropped", "0"),
                startedAt = json.optString("started_at"),
                mappings = details,
                network = NetworkSnapshot(
                    nat = NATSnapshot.fromJson(network.optJSONObject("nat")),
                    handle = network.optString("handle", "0"), transport = network.optString("transport", "none"),
                    interfaceName = network.optString("interface"), addresses = strings("addresses"), dns = strings("dns"),
                    available = network.optBoolean("available"), validated = network.optBoolean("validated"), metered = network.optBoolean("metered"),
                ),
                transport = capabilities.optString("transport", "ICE / 固定入口直连 / QUIC / hole"),
                liveConfiguration = capabilities.optBoolean("live_configuration"),
                networkBinding = capabilities.optBoolean("network_binding"),
                peers = json.optJSONArray("peer_transports")?.let { array -> (0 until array.length()).map { PeerSnapshot.fromJson(array.getJSONObject(it)) } }.orEmpty(),
                voice = VoiceSnapshot(
                    enabled = voice.optBoolean("enabled"), muted = voice.optBoolean("muted"), state = voice.optString("state", "disabled"),
                    captureState = voice.optString("capture_state", "waiting"), capturedFrames = voice.optString("captured_frames", "0"), mixedFrames = voice.optString("mixed_frames", "0"),
                    members = voice.optJSONArray("members")?.let { array -> (0 until array.length()).map { item ->
                        val member = array.getJSONObject(item)
                        VoiceMemberSnapshot(member.optString("device_name"), member.optBoolean("voice"), member.optString("signal_state"), member.optString("transport_state"), member.optString("media_state"), member.optString("transport_id"), member.optString("transport_generation", "0"), local = member.optBoolean("local"))
                    } }.orEmpty(),
                    peers = voice.optJSONArray("peers")?.let { array -> (0 until array.length()).map { item ->
                        val peer = array.getJSONObject(item)
                        VoicePeerSnapshot(peer.optString("peer_id"), peer.optString("transport_id"), peer.optString("generation", "0"), peer.optString("state"), peer.optString("path"), peer.optInt("bitrate"), peer.optString("packet_loss", "0"), peer.optInt("queue_depth"), peer.optString("queue_drops", "0"), peer.optString("datagram_drops", "0"), peer.optInt("jitter_depth"),
                            mediaState = peer.optString("media_state", "waiting"), sentFrames = peer.optString("sent_frames", "0"), receivedFrames = peer.optString("received_frames", "0"), decodedFrames = peer.optString("decoded_frames", "0"), concealedFrames = peer.optString("concealed_frames", "0"))
                    } }.orEmpty(),
                ),
            )
        }

        fun failure(code: String, message: String) = CoreSnapshot(
            engineState = "error", errorCode = code, errorMessage = message,
        )
    }
}
