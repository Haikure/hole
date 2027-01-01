package dev.hole.app.ui

import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.ArrowForward
import androidx.compose.material.icons.automirrored.rounded.List
import androidx.compose.material.icons.rounded.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.vectorResource
import androidx.annotation.DrawableRes
import dev.hole.app.R
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp

internal val primaryRoutes = setOf("home", "config", "details", "voice", "settings")
internal data class Destination(val route: String, val title: String, @DrawableRes val icon: Int)
internal val destinations = listOf(
    Destination("home", "首页", R.drawable.ic_home),
    Destination("config", "服务", R.drawable.ic_services),
    Destination("details", "连接", R.drawable.ic_connections),
    Destination("voice", "语音", R.drawable.ic_voice),
    Destination("settings", "设置", R.drawable.ic_settings),
)

@Composable
fun AppNavigation(route: String, onNavigate: (String) -> Unit) {
    NavigationDock(destinations.map { it.title }, destinations.map { ImageVector.vectorResource(it.icon) },
        destinations.indexOfFirst { it.route == route }.coerceAtLeast(0),
        onSelect = { onNavigate(destinations[it].route) })
}

@Composable
fun SettingsHub(
    backgroundTitle: String = "后台运行",
    backgroundSummary: String = "悬浮球、电池与自动恢复",
    showReleaseUpdate: Boolean = true,
    onNavigate: (String) -> Unit,
) {
    val floatingInset = LocalFloatingInset.current
    HoleScaffold(title = "设置") { insets ->
        HoleLazyColumn(Modifier.padding(insets).testTag("settings-hub"), contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = 16.dp, bottom = floatingInset + 16.dp), verticalArrangement = Arrangement.spacedBy(24.dp)) {
            item { HoleSettingsGroup("连接") {
                SettingsLink("房间与身份", "服务器、房间、设备名", Icons.Rounded.Home) { onNavigate("connection-settings") }
                SettingsLink("连接方式", "直连与中继", Icons.Rounded.Settings) { onNavigate("transport") }
                SettingsLink("NAT 检测", "映射、过滤与端口特征", Icons.Rounded.NetworkCheck) { onNavigate("nat-detection") }
                SettingsLink(backgroundTitle, backgroundSummary, Icons.Rounded.Refresh) { onNavigate("background") }
            } }
            item { HoleSettingsGroup("应用") {
                SettingsLink("外观", "颜色与显示模式", Icons.Rounded.Edit) { onNavigate("appearance") }
                SettingsLink("配置文件", "导入与导出", Icons.AutoMirrored.Rounded.List) { onNavigate("transfer") }
                if (showReleaseUpdate) {
                    SettingsLink("检查更新", "获取最新正式发行版", Icons.Rounded.Download) { onNavigate("release-update") }
                }
            } }
        }
    }
}

@Composable
private fun SettingsLink(title: String, subtitle: String, icon: ImageVector, onClick: () -> Unit) {
    if (isWearUi()) {
        Surface(onClick = onClick, modifier = Modifier.pressDragFeedback(), shape = MaterialTheme.shapes.medium, color = androidx.compose.ui.graphics.Color.Transparent) {
            Row(Modifier.fillMaxWidth().heightIn(min = 52.dp).padding(horizontal = 4.dp, vertical = 6.dp), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                Icon(icon, null, Modifier.size(18.dp), tint = MaterialTheme.colorScheme.primary)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    Text(title, style = MaterialTheme.typography.titleSmall)
                    Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                Icon(Icons.AutoMirrored.Rounded.ArrowForward, null, Modifier.size(18.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        return
    }
    Surface(onClick = onClick, modifier = Modifier.pressDragFeedback(), color = androidx.compose.ui.graphics.Color.Transparent, shape = MaterialTheme.shapes.medium) {
        ListItem(
            supportingContent = { Text(subtitle) },
            leadingContent = { Icon(icon, null, tint = MaterialTheme.colorScheme.primary) },
            trailingContent = { Icon(Icons.AutoMirrored.Rounded.ArrowForward, null, Modifier.size(20.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant) },
            colors = ListItemDefaults.colors(containerColor = androidx.compose.ui.graphics.Color.Transparent),
            content = { Text(title) },
        )
    }
}
