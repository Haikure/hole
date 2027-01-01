package dev.hole.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material.icons.Icons
import androidx.compose.ui.res.painterResource
import dev.hole.app.R
import androidx.compose.material.icons.rounded.SignalCellularAlt
import androidx.compose.material.icons.rounded.Lan
import androidx.compose.material.icons.rounded.Wifi
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.hole.app.ConfigUiState
import dev.hole.corebridge.CoreFault
import dev.hole.corebridge.CoreSnapshot
import kotlinx.coroutines.launch

@Composable
internal fun HomeScreen(
    snapshot: CoreSnapshot,
    configState: ConfigUiState,
    commandError: String?,
    snackbarHostState: SnackbarHostState? = null,
    onOpenSettings: () -> Unit,
    modifier: Modifier = Modifier,
    onOpenDetails: () -> Unit = {},
    onNavigate: (String) -> Unit = {},
    telemetry: HomeTelemetrySnapshot = rememberHomeTelemetry(snapshot),
) {
    val floatingInset = LocalFloatingInset.current
    val listState = rememberLazyListState()
    val scope = rememberCoroutineScope()
    var selectedTransportKey by rememberSaveable { mutableStateOf<String?>(null) }
    val peers = if (snapshot.runRequested) snapshot.peers else emptyList()
    val selectedPeer = peers.firstOrNull { peerMetricKey(it) == selectedTransportKey }
    LaunchedEffect(selectedTransportKey, peers) {
        if (selectedTransportKey != null && selectedPeer == null) selectedTransportKey = null
    }

    HoleScaffold(
        title = "hole",
        modifier = modifier,
        actions = { HoleSettingsButton(onOpenSettings) },
        snackbarHost = { snackbarHostState?.let { HoleSnackbarHost(it) } },
    ) { insets ->
        HoleLazyColumn(
            Modifier.fillMaxSize().padding(insets).testTag("dashboard"),
            state = listState,
            contentPadding = PaddingValues(
                start = if (isWearUi()) 12.dp else 16.dp,
                end = if (isWearUi()) 12.dp else 16.dp,
                top = 12.dp,
                bottom = floatingInset + 16.dp,
            ),
            verticalArrangement = Arrangement.spacedBy(if (isWearUi()) 12.dp else 14.dp),
        ) {
            item {
                HomeConnectionStatus(snapshot) {
                    HomeIdentity(configState.config.connection.room, configState.config.connection.deviceName, snapshot.network.transport)
                }
            }
            if (configState.loaded && !snapshot.configured) item {
                HoleButton("配置连接", { onNavigate("connection-settings") }, Modifier.fillMaxWidth())
            }
            item(key = "home-metric") { HomeMetricPanel(telemetry, selectedPeer, hasOnlinePeer = peers.any { it.isOnline }) }
            item(key = "home-routes") {
                HomeConnectionGraph(
                    peers = peers,
                    deviceName = configState.config.connection.deviceName,
                    selectedTransportKey = selectedTransportKey,
                    peerRates = telemetry.peerRates,
                    onSelectPeer = { key ->
                        selectedTransportKey = key
                        val layout = listState.layoutInfo
                        val metric = layout.visibleItemsInfo.firstOrNull { it.key == "home-metric" }
                        if (metric == null || metric.offset < layout.viewportStartOffset) {
                            layout.visibleItemsInfo.firstOrNull { it.key == "home-routes" }?.let { graph ->
                                scope.launch { listState.animateScrollToItem(graph.index - 1) }
                            }
                        }
                    },
                    onOpenDetails = onOpenDetails,
                )
            }
            item { NATDetectionEntry(snapshot.natDiagnostic) { onNavigate("nat-detection") } }
            val fault = snapshot.fault ?: snapshot.errorCode?.let { CoreFault(it, snapshot.errorMessage.orEmpty()) }
            if (fault != null) item { ConnectionFaultNotice(fault) }
            listOfNotNull(configState.lastError, commandError).distinct().forEach { error ->
                item { Text(error, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodyMedium) }
            }
        }
    }
}

@Composable
private fun HomeIdentity(room: String, device: String, network: String) {
    val ink = Color.White.copy(alpha = .88f)
    Row(
        Modifier.fillMaxWidth().padding(start = screenSpacing(18.dp), end = screenSpacing(18.dp), top = screenSpacing(14.dp)),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(painterResource(R.drawable.ic_connections), null, Modifier.size(16.dp), tint = ink)
        Text(listOf(room.ifBlank { "尚未设置房间" }, device).filter { it.isNotBlank() }.joinToString(" · "),
            Modifier.weight(1f), style = MaterialTheme.typography.labelLarge, color = ink,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
        val networkIcon = when (network) {
            "Wi-Fi" -> Icons.Rounded.Wifi
            "移动网络" -> Icons.Rounded.SignalCellularAlt
            "以太网" -> Icons.Rounded.Lan
            else -> null
        }
        if (networkIcon != null) Icon(networkIcon, null, Modifier.size(17.dp), tint = ink)
        Text(
            network.takeUnless { it.isBlank() || it == "none" } ?: "未连接",
            style = MaterialTheme.typography.labelSmall,
            color = ink,
            maxLines = 1,
            textAlign = TextAlign.End,
        )
    }
}

fun engineLabel(snapshot: CoreSnapshot): String = when (snapshot.engineState) {
    "loading" -> "正在加载"
    "stopped" -> if (snapshot.configured) "已停止" else "未配置"
    "starting" -> "正在启动"
    "running" -> "运行中"
    "stopping" -> "正在停止"
    "reconfiguring" -> "应用配置中"
    "recovering" -> "等待网络"
    "error" -> "核心异常"
    else -> snapshot.engineState
}

fun signalLabel(state: String): String = when (state) {
    "disconnected" -> "未连接"
    "connecting" -> "连接中"
    "joining" -> "加入房间中"
    "joined" -> "已加入"
    "delegated" -> "通过房间设备接收信令"
    "reconnecting" -> "等待重连"
    "error" -> "连接异常"
    else -> state
}
