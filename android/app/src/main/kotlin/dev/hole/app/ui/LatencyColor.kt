package dev.hole.app.ui

import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance

internal fun latencyColor(rtt: Long?, dark: Boolean, unknown: Color): Color = when {
    rtt == null || rtt <= 0 -> unknown
    rtt < 50 -> if (dark) Color(0xFF43CE87) else Color(0xFF086438)
    rtt < 100 -> if (dark) Color(0xFFACE69B) else Color(0xFF477B34)
    rtt < 150 -> if (dark) Color(0xFFFFD660) else Color(0xFF886600)
    else -> if (dark) Color(0xFFFF9393) else Color(0xFFB02A37)
}

@Composable
internal fun latencyColor(rtt: Long?): Color {
    val colors = MaterialTheme.colorScheme
    return latencyColor(rtt, colors.surface.luminance() < .4f, colors.onSurfaceVariant)
}
