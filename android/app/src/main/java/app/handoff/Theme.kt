package app.handoff

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.ExperimentalTextApi
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontVariation
import androidx.compose.ui.text.font.FontWeight

/** A soft fill and the text on it: the web app's coloured pills (bg-red-50 text-red-700 and so on). */
@Immutable
data class Tint(val bg: Color, val fg: Color)

// The web app's design tokens (web/src/index.css), mapped 1:1. hc is the accessor: colours Material 3
// doesn't carry live here, the scheme maps the rest.
@Immutable
data class HandoffColors(
    val dark: Boolean,
    val bg: Color, val fg: Color, val card: Color, val popover: Color,
    val muted: Color, val accent: Color, val border: Color, val input: Color,
    val mutedFg: Color, val primary: Color, val primaryFg: Color,
    val unseen: Color, val destructive: Color, val violet: Color,
    val red: Tint, val orange: Tint, val amber: Tint, val green: Tint, val blue: Tint, val agent: Tint,
)

private val Light = HandoffColors(
    dark = false,
    bg = Color(0xFFFFFFFF), fg = Color(0xFF1A1A1A), card = Color(0xFFFFFFFF), popover = Color(0xFFFFFFFF),
    muted = Color(0x0A000000), accent = Color(0x0F000000), border = Color(0x14000000), input = Color(0x24000000),
    mutedFg = Color(0xFF737373), primary = Color(0xFF1A1A1A), primaryFg = Color(0xFFFAFAFA),
    unseen = Color(0xFFF99C00), destructive = Color(0xFFDC2626), violet = Color(0xFF7F22FE),
    red = Tint(Color(0xFFFEF2F2), Color(0xFFC10007)), orange = Tint(Color(0xFFFFF7ED), Color(0xFFCA3500)),
    amber = Tint(Color(0xFFFFFBEB), Color(0xFF973C00)), green = Tint(Color(0xFFF0FDF4), Color(0xFF008236)),
    blue = Tint(Color(0xFFEFF6FF), Color(0xFF1447E6)), agent = Tint(Color(0xFFEDE9FE), Color(0xFF7008E7)),
)

private val Dark = HandoffColors(
    dark = true,
    bg = Color(0xFF0A0A0A), fg = Color(0xFFFAFAFA), card = Color(0xFF141414), popover = Color(0xFF171717),
    muted = Color(0x0DFFFFFF), accent = Color(0x14FFFFFF), border = Color(0x1AFFFFFF), input = Color(0x26FFFFFF),
    mutedFg = Color(0xFFA3A3A3), primary = Color(0xFFFAFAFA), primaryFg = Color(0xFF0A0A0A),
    unseen = Color(0xFFFCBB00), destructive = Color(0xFFF87171), violet = Color(0xFFA684FF),
    red = Tint(Color(0xFF460809), Color(0xFFFFA2A2)), orange = Tint(Color(0xFF441306), Color(0xFFFFB86A)),
    amber = Tint(Color(0xFF461901), Color(0xFFFEE685)), green = Tint(Color(0xFF032E15), Color(0xFF7BF1A8)),
    blue = Tint(Color(0xFF162456), Color(0xFF8EC5FF)), agent = Tint(Color(0xFF4D179A), Color(0xFFC4B4FF)),
)

private val LocalHc = staticCompositionLocalOf { Light }

/** The app's token colours for the current theme. */
val hc: HandoffColors
    @Composable get() = LocalHc.current

@OptIn(ExperimentalTextApi::class)
private val Inter = FontFamily(listOf(FontWeight.Normal, FontWeight.Medium, FontWeight.SemiBold, FontWeight.Bold).map {
    Font(R.font.inter, it, variationSettings = FontVariation.Settings(FontVariation.weight(it.weight)))
})

private val Type = Typography().run {
    fun TextStyle.inter() = copy(fontFamily = Inter, letterSpacing = TextStyle.Default.letterSpacing)
    Typography(
        displayLarge.inter(), displayMedium.inter(), displaySmall.inter(),
        headlineLarge.inter(), headlineMedium.inter(), headlineSmall.inter(),
        titleLarge.inter(), titleMedium.inter(), titleSmall.inter(),
        bodyLarge.inter(), bodyMedium.inter(), bodySmall.inter(),
        labelLarge.inter(), labelMedium.inter(), labelSmall.inter(),
    )
}

@Composable
fun isDark(theme: String) = when (theme) { "light" -> false; "dark" -> true; else -> isSystemInDarkTheme() }

@Composable
fun HandoffTheme(dark: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    val c = if (dark) Dark else Light
    val scheme = (if (dark) darkColorScheme() else lightColorScheme()).copy(
        background = c.bg, onBackground = c.fg, surface = c.bg, onSurface = c.fg,
        surfaceVariant = c.card, onSurfaceVariant = c.mutedFg,
        primary = c.primary, onPrimary = c.primaryFg, primaryContainer = c.primary, onPrimaryContainer = c.primaryFg,
        secondaryContainer = c.accent, onSecondaryContainer = c.fg, tertiary = c.violet, onTertiary = c.primaryFg,
        error = c.destructive, outline = c.input, outlineVariant = c.border,
        inverseSurface = c.primary, inverseOnSurface = c.primaryFg, inversePrimary = c.primaryFg,
        surfaceContainerLowest = c.card, surfaceContainerLow = c.popover, surfaceContainer = c.popover,
        surfaceContainerHigh = c.popover, surfaceContainerHighest = c.popover,
    )
    CompositionLocalProvider(LocalHc provides c) {
        MaterialTheme(colorScheme = scheme, typography = Type) {
            androidx.compose.material3.ProvideTextStyle(MaterialTheme.typography.bodyMedium, content)
        }
    }
}
