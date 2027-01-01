package dev.hole.app.ui

import androidx.annotation.DrawableRes
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.res.vectorResource
import dev.hole.app.R
import dev.hole.corebridge.PeerSnapshot

@Composable
internal fun pageIcon(@DrawableRes resource: Int) = ImageVector.vectorResource(resource)

@Composable
internal fun peerIcon(peer: PeerSnapshot?) = pageIcon(when (peer?.platform?.lowercase()) {
    "cli" -> R.drawable.ic_server
    "phone" -> R.drawable.ic_phone
    "wear" -> R.drawable.ic_wear
    else -> R.drawable.ic_desktop
})
