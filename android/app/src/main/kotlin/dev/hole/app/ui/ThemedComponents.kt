package dev.hole.app.ui

import androidx.annotation.DrawableRes
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.spring
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.runtime.remember
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.lerp
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.*
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.platform.LocalLayoutDirection
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Add
import dev.hole.app.R
import kotlin.math.roundToInt

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun HoleScaffold(
    title: String, modifier: Modifier = Modifier, largeTitle: Boolean = false,
    navigationIcon: @Composable () -> Unit = {}, actions: @Composable RowScope.() -> Unit = {},
    floatingActions: @Composable RowScope.() -> Unit = {}, snackbarHost: @Composable () -> Unit = {},
    @DrawableRes titleIcon: Int = R.drawable.ic_info,
    content: @Composable (PaddingValues) -> Unit,
) {
    if (isWearUi()) {
        androidx.compose.runtime.CompositionLocalProvider(LocalWearPageChrome provides WearPageChrome(title, titleIcon, navigationIcon, actions, floatingActions)) {
            Box(modifier.fillMaxSize().imePadding().background(MaterialTheme.colorScheme.background)) {
                content(PaddingValues(0.dp))
                snackbarHost()
            }
        }
        return
    }
    val scrollBehavior = if (largeTitle) TopAppBarDefaults.exitUntilCollapsedScrollBehavior() else TopAppBarDefaults.pinnedScrollBehavior()
    Scaffold(
        modifier = modifier.imePadding().nestedScroll(scrollBehavior.nestedScrollConnection),
        topBar = {
            if (largeTitle) {
                LargeTopAppBar(
                    title = { PageHeading(title, titleIcon) },
                    navigationIcon = navigationIcon,
                    actions = actions,
                    scrollBehavior = scrollBehavior,
                    colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                )
            } else {
                TopAppBar(
                    title = { PageHeading(title, titleIcon, style = MaterialTheme.typography.titleLarge) },
                    navigationIcon = navigationIcon, actions = actions, scrollBehavior = scrollBehavior,
                    colors = TopAppBarDefaults.topAppBarColors(containerColor = MaterialTheme.colorScheme.background),
                )
            }
        },
        contentWindowInsets = if (LocalFloatingInset.current > 0.dp) WindowInsets.systemBars.only(WindowInsetsSides.Top + WindowInsetsSides.Horizontal) else ScaffoldDefaults.contentWindowInsets,
        containerColor = MaterialTheme.colorScheme.background,
        floatingActionButton = { Row(horizontalArrangement = Arrangement.spacedBy(12.dp), content = floatingActions) },
        snackbarHost = snackbarHost, content = content,
    )
}

@Composable
internal fun PageHeading(title: String, @DrawableRes icon: Int, modifier: Modifier = Modifier, style: TextStyle = LocalTextStyle.current) {
    Row(modifier.semantics { heading() }, verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(if (isWearUi()) 4.dp else 8.dp, Alignment.CenterHorizontally)) {
        Icon(pageIcon(icon), null, Modifier.size(if (isWearUi()) 16.dp else 22.dp), tint = MaterialTheme.colorScheme.primary)
        Text(title, style = style, maxLines = if (isWearUi()) 2 else 1, overflow = TextOverflow.Ellipsis)
    }
}

@Composable fun HoleBackButton(onClick: () -> Unit) = HoleIconButton(onClick) { Icon(pageIcon(R.drawable.ic_back), "返回") }
@Composable fun HoleAddButton(label: String, onClick: () -> Unit) = HoleIconButton(onClick, tonal = true) { Icon(Icons.Rounded.Add, label) }
@Composable fun HoleSectionTitle(text: String) = Text(
    text,
    style = MaterialTheme.typography.titleMedium,
    color = MaterialTheme.colorScheme.primary,
    modifier = Modifier.padding(start = 8.dp, top = 8.dp, bottom = 4.dp).semantics { heading() },
)

@Composable
fun HoleSettingsGroup(title: String, content: @Composable ColumnScope.() -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        HoleSectionTitle(title)
        RaisedPanel(Modifier.fillMaxWidth()) {
            Column(
                Modifier.padding(screenSpacing(12.dp)),
                verticalArrangement = Arrangement.spacedBy(14.dp),
                content = content,
            )
        }
    }
}

@Composable
fun HoleSwitchPreference(title: String, summary: String, label: String = title, checked: Boolean, enabled: Boolean = true,
    insideMargin: PaddingValues = PaddingValues(16.dp), onCheckedChange: (Boolean) -> Unit) {
    if (isWearUi()) {
        Row(Modifier.fillMaxWidth().padding(4.dp), verticalAlignment = Alignment.CenterVertically) {
            Column(Modifier.weight(1f).padding(end = 6.dp)) {
                Text(title, style = MaterialTheme.typography.titleSmall)
                if (summary.length <= 18) Text(summary, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                else HoleInfoButton(title) { Text(summary) }
            }
            HoleSwitch(checked, onCheckedChange, label, enabled = enabled)
        }
        return
    }
    Row(Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(insideMargin), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f).padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall)
            if (summary.length <= 18) Text(summary, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (summary.length > 18) HoleInfoButton(title) { Text(summary) }
        HoleSwitch(checked, onCheckedChange, label, enabled = enabled)
    }
}

@Composable
fun HoleCard(modifier: Modifier = Modifier, outlined: Boolean = false,
    containerColor: Color = MaterialTheme.colorScheme.surfaceContainerLow, content: @Composable ColumnScope.() -> Unit) {
    RaisedPanel(modifier, containerColor, content = content)
}

@Composable
fun HoleButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, secondary: Boolean = false,
    onHorizontalRelease: ((Boolean) -> Unit)? = null) {
    val interaction = remember { MutableInteractionSource() }
    val animated = modifier.pressDragFeedback(enabled, onHorizontalRelease)
    if (secondary) OutlinedButton(onClick = onClick, modifier = animated, enabled = enabled, shapes = ButtonDefaults.shapes(), interactionSource = interaction) { Text(text) }
    else Button(onClick = onClick, modifier = animated, enabled = enabled, shapes = ButtonDefaults.shapes(), interactionSource = interaction) { Text(text) }
}
@Composable fun HoleTextButton(text: String, onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true,
    onHorizontalRelease: ((Boolean) -> Unit)? = null) =
    TextButton(onClick = onClick, modifier = modifier.pressDragFeedback(enabled, onHorizontalRelease), enabled = enabled, shapes = ButtonDefaults.shapes()) { Text(text) }
@Composable fun HoleIconButton(onClick: () -> Unit, modifier: Modifier = Modifier, tonal: Boolean = false, content: @Composable () -> Unit) {
    val interaction = remember { MutableInteractionSource() }
    val animated = modifier.then(if (isWearUi()) Modifier.size(36.dp) else Modifier).pressDragFeedback()
    val shapes = IconButtonDefaults.shapes()
    if (tonal) FilledTonalIconButton(onClick = onClick, modifier = animated, shapes = shapes, interactionSource = interaction, content = content)
    else IconButton(onClick = onClick, modifier = animated, shapes = shapes, interactionSource = interaction, content = content)
}
@Composable
fun HoleSwitch(checked: Boolean, onCheckedChange: (Boolean) -> Unit, label: String, modifier: Modifier = Modifier, enabled: Boolean = true) {
    val density = LocalDensity.current
    val travel = with(density) { 20.dp.toPx() }
    val direction = if (LocalLayoutDirection.current == LayoutDirection.Rtl) -1 else 1
    var pull by remember { mutableStateOf<Offset?>(null) }
    val start = if (checked) 1f else 0f
    val fraction by animateFloatAsState(
        (start + direction * (pull?.x ?: 0f) / travel).coerceIn(0f, 1f),
        spring(dampingRatio = .86f, stiffness = 1000f), label = "switch thumb position",
    )
    val scale by animateFloatAsState(if (pull != null) .97f else 1f, spring(), label = "switch press")
    val thumbSize = 16.dp + 8.dp * fraction
    val colors = MaterialTheme.colorScheme
    Box(
        modifier.size(52.dp, 48.dp).semantics { contentDescription = label }
            .toggleable(checked, interactionSource = remember { MutableInteractionSource() }, indication = null,
                enabled = enabled, role = Role.Switch, onValueChange = onCheckedChange)
            .trackPressDrag(enabled, { pull = it }) { wantOn -> if (wantOn != checked) onCheckedChange(wantOn) }
            .graphicsLayer { alpha = if (enabled) 1f else .38f; scaleX = scale; scaleY = scale },
        contentAlignment = Alignment.CenterStart,
    ) {
        Box(Modifier.size(52.dp, 32.dp)
            .background(lerp(colors.surfaceContainerHigh, colors.primary, fraction), CircleShape)
            .border(2.dp, lerp(colors.outline, colors.primary, fraction), CircleShape))
        Box(Modifier.offset { IntOffset(with(density) { (16.dp - thumbSize / 2).toPx() + travel * fraction }.roundToInt(), 0) }
            .size(thumbSize).background(lerp(colors.outline, colors.onPrimary, fraction), CircleShape))
    }
}

@Composable
fun HoleTextField(value: String, onValueChange: (String) -> Unit, label: String, modifier: Modifier = Modifier,
    supportingText: @Composable (() -> Unit)? = null, isError: Boolean = false, singleLine: Boolean = false,
    visualTransformation: VisualTransformation = VisualTransformation.None, keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
    trailingIcon: @Composable (() -> Unit)? = null) {
    OutlinedTextField(value, onValueChange, modifier.then(if (isWearUi()) Modifier.semantics { contentDescription = label } else Modifier), label = { Text(label) }, supportingText = if (isError) supportingText else null,
        isError = isError, singleLine = singleLine, visualTransformation = visualTransformation,
        keyboardOptions = keyboardOptions, trailingIcon = if (trailingIcon != null || supportingText != null || isError) ({
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (isError) Icon(pageIcon(R.drawable.ic_alert), null, Modifier.size(18.dp), tint = MaterialTheme.colorScheme.error)
                if (supportingText != null && !isError) HoleInfoButton(label, supportingText)
                trailingIcon?.invoke()
            }
        }) else null, shape = MaterialTheme.shapes.medium)
}

@Composable
fun HoleInfoButton(title: String, content: @Composable () -> Unit) {
    var open by rememberSaveable { mutableStateOf(false) }
    HoleIconButton(onClick = { open = true }, modifier = if (isWearUi()) Modifier.size(32.dp) else Modifier) {
        Icon(pageIcon(R.drawable.ic_info), contentDescription = "$title 说明", modifier = Modifier.size(20.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
    }
    if (open && isWearUi()) {
        WearDialog({ open = false }) {
            HoleScrollColumn(Modifier.fillMaxSize()) {
                Text(title, style = MaterialTheme.typography.titleMedium)
                content()
                HoleButton("知道了", { open = false }, Modifier.fillMaxWidth())
            }
        }
    } else if (open) AlertDialog(
        onDismissRequest = { open = false },
        title = { PageHeading(title, R.drawable.ic_info) },
        text = { Column(Modifier.verticalScroll(rememberScrollState())) { content() } },
        confirmButton = { HoleTextButton("知道了", { open = false }) },
    )
}

@Composable
fun HoleHelp(title: String, text: String) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
        Text(title, Modifier.weight(1f), style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        HoleInfoButton(title) { Text(text) }
    }
}

@Composable
fun HoleSingleChoice(options: List<Pair<String, String>>, selectedValue: String, onSelect: (String) -> Unit, modifier: Modifier = Modifier) {
    val track = MaterialTheme.colorScheme.surfaceContainerHigh
    Box(modifier.fillMaxWidth().clip(androidx.compose.foundation.shape.RoundedCornerShape(10.dp)).background(track).padding(horizontal = 3.dp, vertical = 2.dp)) {
        LiquidSelection(options.map { it.second }, options.indexOfFirst { it.first == selectedValue }.coerceAtLeast(0), { onSelect(options[it].first) })
    }
}

@Composable
fun FloatingIconAction(icon: androidx.compose.ui.graphics.vector.ImageVector, label: String, onClick: () -> Unit, enabled: Boolean = true) {
    val interaction = remember { MutableInteractionSource() }
    FloatingSurface(Modifier.pressDragFeedback(enabled)) {
        Box(Modifier.size(if (isWearUi()) 44.dp else 56.dp).clickable(interactionSource = interaction, indication = null, enabled = enabled, role = Role.Button, onClick = onClick), contentAlignment = Alignment.Center) {
            Icon(icon, label, Modifier.size(24.dp), tint = MaterialTheme.colorScheme.primary.copy(alpha = if (enabled) 1f else .38f))
        }
    }
}
