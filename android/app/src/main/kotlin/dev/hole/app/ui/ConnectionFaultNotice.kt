package dev.hole.app.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import dev.hole.corebridge.CoreFault

@Composable
fun ConnectionFaultNotice(fault: CoreFault) {
    var expanded by remember(fault) { mutableStateOf(false) }
    val isError = fault.severity == "error"
    val colors = MaterialTheme.colorScheme
    HoleCard(containerColor = if (isError) colors.errorContainer else colors.surfaceContainerHigh) {
        Column(Modifier.fillMaxWidth().padding(screenSpacing(16.dp)), verticalArrangement = Arrangement.spacedBy(8.dp)) {
            val color = if (isError) colors.onErrorContainer else colors.onSurface
            Text(fault.title.ifBlank { "连接提示" }, style = MaterialTheme.typography.titleSmall, color = color)
            val hint = fault.hint.ifBlank { connectionIssue(fault.code) }
            Text(hint, style = MaterialTheme.typography.bodyMedium, color = color)
            if (fault.message.isNotBlank() || fault.code.isNotBlank()) {
                TextButton(onClick = { expanded = !expanded }) { Text(if (expanded) "收起详情" else "查看详情") }
                if (expanded) {
                    Text(listOf(fault.code, fault.message).filter { it.isNotBlank() }.joinToString("\n"),
                        style = MaterialTheme.typography.bodySmall, color = color)
                }
            }
        }
    }
}
