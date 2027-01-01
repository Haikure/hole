package dev.hole.app.ui

import dev.hole.app.R
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Add
import androidx.compose.material.icons.rounded.Delete
import androidx.compose.material.icons.rounded.Build
import androidx.compose.material3.Icon
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp

/**
 * 支持从右向左滑动删除的列表行：背景为删除色，达到阈值后触发 [onDelete]。
 * 行上同时暴露自定义无障碍删除操作，读屏用户不需要滑动也能删除。
 */
@Composable
fun SwipeDismissRow(
    onDelete: () -> Unit,
    modifier: Modifier = Modifier,
    deleteLabel: String = "删除",
    content: @Composable () -> Unit,
) {
    SwipeToDismissBox(
        state = rememberSwipeToDismissBoxState(),
        modifier = modifier,
        onDismiss = { if (it == SwipeToDismissBoxValue.EndToStart) onDelete() },
        enableDismissFromStartToEnd = false,
        backgroundContent = {
            Row(
                Modifier
                    .fillMaxSize()
                    .clip(MaterialTheme.shapes.extraLarge)
                    .background(MaterialTheme.colorScheme.errorContainer)
                    .padding(end = 24.dp),
                horizontalArrangement = Arrangement.End,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(
                    Icons.Rounded.Delete,
                    contentDescription = deleteLabel,
                    tint = MaterialTheme.colorScheme.onErrorContainer,
                )
            }
        },
    ) {
        content()
    }
}

/**
 * 列表条目：标题、说明、可选状态行、独立开关；整行点击进入编辑，
 * 开关只切换启用状态，不触发行编辑。
 */
@Composable
fun MappingRow(
    title: String,
    subtitle: String,
    status: String?,
    direction: String = "",
    enabled: Boolean,
    onToggle: (Boolean) -> Unit,
    onEdit: () -> Unit,
    onDelete: () -> Unit,
    modifier: Modifier = Modifier,
) {
    if (isWearUi()) {
        SwipeDismissRow(onDelete, modifier) {
            HoleCard(Modifier.fillMaxWidth().semantics {
                customActions = listOf(CustomAccessibilityAction("删除") { onDelete(); true })
            }) {
                Column(Modifier.padding(10.dp)) {
                    Row(Modifier.fillMaxWidth().pressDragFeedback().clip(MaterialTheme.shapes.medium).clickable(onClickLabel = "编辑 $title", onClick = onEdit),
                        verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Surface(shape = RoundedCornerShape(8.dp), color = MaterialTheme.colorScheme.primaryContainer) {
                            Icon(if (direction == "提供") pageIcon(R.drawable.ic_provide) else pageIcon(R.drawable.ic_consume), direction,
                                Modifier.padding(6.dp).size(18.dp), tint = MaterialTheme.colorScheme.onPrimaryContainer)
                        }
                        Column(Modifier.weight(1f)) {
                            Text(title, style = MaterialTheme.typography.titleMedium)
                            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                    }
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(status.orEmpty(), Modifier.weight(1f), style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
                        HoleSwitch(enabled, onToggle, "启用 $title")
                    }
                }
            }
        }
        return
    }
    SwipeDismissRow(onDelete = onDelete, modifier = modifier) {
        HoleCard(
            modifier = Modifier
                .fillMaxWidth()
                .semantics {
                    customActions = listOf(CustomAccessibilityAction("删除") { onDelete(); true })
                },
            containerColor = if (enabled) MaterialTheme.colorScheme.surface else MaterialTheme.colorScheme.surfaceContainerLow,
        ) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 88.dp).padding(horizontal = 14.dp, vertical = 12.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(
                    Modifier
                        .weight(1f)
                        .pressDragFeedback().clip(MaterialTheme.shapes.medium)
                        .clickable(onClickLabel = "编辑 $title", onClick = onEdit),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Surface(
                        modifier = Modifier.size(46.dp),
                        shape = RoundedCornerShape(12.dp),
                        color = if (enabled) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceContainerHighest,
                        contentColor = if (enabled) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurfaceVariant,
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            Icon(
                                when (direction) {
                                    "提供" -> pageIcon(R.drawable.ic_provide)
                                    "使用" -> pageIcon(R.drawable.ic_consume)
                                    else -> Icons.Rounded.Build
                                },
                                contentDescription = when (direction) { "提供" -> "提供服务"; "使用" -> "使用服务"; else -> "服务映射" },
                                modifier = Modifier.size(24.dp),
                            )
                        }
                    }
                    Column(Modifier.padding(start = 13.dp, end = 8.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        Text(title, style = MaterialTheme.typography.titleMedium)
                        Text(
                            subtitle,
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        if (status != null) {
                            Text(
                                status,
                                style = MaterialTheme.typography.labelSmall,
                                color = if (enabled) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
                HoleSwitch(checked = enabled, onCheckedChange = onToggle, label = "启用 $title")
            }
        }
    }
}

/** 区域标题 + 右侧"新增"按钮，两个区域各自独立，不共用一个全局按钮。 */
@Composable
fun SectionHeader(
    title: String,
    subtitle: String?,
    addLabel: String,
    onAdd: () -> Unit,
    @androidx.annotation.DrawableRes icon: Int,
    modifier: Modifier = Modifier,
) {
    if (isWearUi()) {
        Row(modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Icon(pageIcon(icon), null, Modifier.padding(end = 4.dp).size(16.dp), tint = MaterialTheme.colorScheme.primary)
            Text(title, Modifier.weight(1f).semantics { heading() }, style = MaterialTheme.typography.titleMedium)
            if (subtitle != null) HoleInfoButton(title) { Text(subtitle) }
            HoleAddButton(addLabel, onAdd)
        }
        return
    }
    Row(modifier.fillMaxWidth().padding(top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Icon(pageIcon(icon), null, Modifier.padding(end = 8.dp).size(20.dp), tint = MaterialTheme.colorScheme.primary)
        Text(title, Modifier.weight(1f).semantics { heading() }, style = MaterialTheme.typography.titleMedium)
        if (subtitle != null) HoleInfoButton(title) { Text(subtitle) }
        FilledTonalButton(
            modifier = Modifier.pressDragFeedback().semantics { contentDescription = addLabel },
            onClick = onAdd,
            shapes = ButtonDefaults.shapes(shape = CircleShape),
            contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 16.dp, vertical = 10.dp),
        ) {
            Icon(Icons.Rounded.Add, contentDescription = null)
            Text("添加", style = MaterialTheme.typography.labelLarge)
        }
    }
}

@Composable
fun HoleEmptyCard(title: String) {
    HoleCard(Modifier.fillMaxWidth(), outlined = true) {
        Column(Modifier.padding(16.dp)) {
            Text(title, style = MaterialTheme.typography.bodyLarge)
        }
    }
}
