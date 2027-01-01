package dev.hole.app.ui

import androidx.compose.material3.SnackbarVisuals
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.ui.Alignment
import androidx.compose.ui.unit.dp
import dev.hole.app.R
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Snackbar
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag

internal data class ErrorSnackbar(override val message: String) : SnackbarVisuals {
    override val actionLabel: String? = null
    override val withDismissAction = false
    override val duration = SnackbarDuration.Short
}

@Composable
private fun SnackbarErrorMessage(message: String) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Icon(pageIcon(R.drawable.ic_alert), null, Modifier.size(18.dp))
        Text(message)
    }
}

internal suspend fun SnackbarHostState.showUndoSnackbar(message: String): SnackbarResult =
    showSnackbar(
        message = message,
        actionLabel = "撤销",
        withDismissAction = true,
        duration = SnackbarDuration.Short,
    )

@Composable
fun HoleSnackbarHost(state: SnackbarHostState, modifier: Modifier = Modifier) {
    SnackbarHost(state, modifier.padding(bottom = LocalFloatingInset.current)) { data ->
        if (isWearUi()) {
            WearDialog({ data.dismiss() }) {
                HoleScrollColumn {
                    if (data.visuals is ErrorSnackbar) SnackbarErrorMessage(data.visuals.message) else Text(data.visuals.message)
                    data.visuals.actionLabel?.let { label -> HoleButton(label, { data.performAction() }) }
                    HoleTextButton("关闭提示", { data.dismiss() })
                }
            }
            return@SnackbarHost
        }
        key(data) {
            SwipeToDismissBox(
                state = rememberSwipeToDismissBoxState(),
                modifier = Modifier.testTag("snackbar-swipe"),
                backgroundContent = {},
                onDismiss = { data.dismiss() },
            ) {
                if (data.visuals is ErrorSnackbar) {
                    Snackbar(shape = MaterialTheme.shapes.large) { SnackbarErrorMessage(data.visuals.message) }
                } else Snackbar(data, shape = MaterialTheme.shapes.large)
            }
        }
    }
}
