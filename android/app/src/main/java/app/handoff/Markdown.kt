package app.handoff

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.CheckBox
import androidx.compose.material.icons.outlined.CheckBoxOutlineBlank
import androidx.compose.material3.Icon
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import org.commonmark.ext.autolink.AutolinkExtension
import org.commonmark.ext.gfm.strikethrough.Strikethrough
import org.commonmark.ext.gfm.strikethrough.StrikethroughExtension
import org.commonmark.ext.gfm.tables.TableBlock
import org.commonmark.ext.gfm.tables.TableCell
import org.commonmark.ext.gfm.tables.TableHead
import org.commonmark.ext.gfm.tables.TablesExtension
import org.commonmark.node.*
import org.commonmark.parser.Parser

private val parser: Parser = Parser.builder()
    .extensions(listOf(TablesExtension.create(), StrikethroughExtension.create(), AutolinkExtension.create()))
    .build()

fun Node.children(): List<Node> = generateSequence(firstChild) { it.next }.toList()

/** The words of a node, without its marks. */
fun plain(n: Node): String = when (n) {
    is org.commonmark.node.Text -> n.literal
    is Code -> n.literal
    is SoftLineBreak, is HardLineBreak -> " "
    else -> n.children().joinToString("") { plain(it) }
}

fun parseMarkdown(text: String): Node = parser.parse(text)

private val taskMark = Regex("^\\[([ xX])]\\s+")

/** Whether a list item is a checklist's ("- [ ] step"), and ticked. */
fun ticked(item: Node): Boolean? =
    ((item.firstChild as? Paragraph)?.firstChild as? org.commonmark.node.Text)?.let { taskMark.find(it.literal) }?.let { it.groupValues[1] != " " }

/**
 * Markdown renders task text, notes and messages: GitHub-flavoured, with @mentions of members marked.
 * Raw HTML shows as the text it is. With breaks, a single line break is a line break.
 */
@Composable
fun Markdown(text: String, modifier: Modifier = Modifier, mentions: List<String> = emptyList(), breaks: Boolean = false, color: Color = hc.fg.copy(alpha = .9f)) {
    val doc = remember(text) { parseMarkdown(text) }
    Column(modifier, verticalArrangement = Arrangement.spacedBy(8.dp)) { Blocks(doc, Look(mentions, breaks, color)) }
}

private data class Look(val mentions: List<String>, val breaks: Boolean, val color: Color)

private val body = TextStyle(fontSize = 15.sp, lineHeight = 22.sp)

@Composable
private fun Blocks(parent: Node, look: Look) {
    for (n in parent.children()) when (n) {
        is Heading -> {
            val size = when (n.level) { 1 -> 20.sp; 2 -> 18.sp; 3 -> 16.sp; else -> 15.sp }
            Inline(n, look, TextStyle(fontSize = size, lineHeight = size * 1.35, fontWeight = FontWeight.SemiBold), Modifier.padding(top = 4.dp).semantics { heading() })
        }
        is Paragraph -> Inline(n, look, body)
        is BulletList, is OrderedList -> Items(n, look)
        is BlockQuote -> {
            val bar = hc.input
            Column(
                Modifier.drawBehind { drawLine(bar, Offset(1.dp.toPx(), 0f), Offset(1.dp.toPx(), size.height), 2.dp.toPx()) }.padding(start = 12.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) { Blocks(n, look.copy(color = hc.mutedFg)) }
        }
        is FencedCodeBlock -> CodeBox(n.literal)
        is IndentedCodeBlock -> CodeBox(n.literal)
        is ThematicBreak -> Line()
        is TableBlock -> Table(n, look)
        is HtmlBlock -> Text(n.literal.trim(), style = body, color = look.color)
        is LinkReferenceDefinition -> Unit
        else -> Blocks(n, look)
    }
}

@Composable
private fun Items(list: Node, look: Look) = Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
    list.children().forEachIndexed { i, item ->
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            when (val done = ticked(item)) {
                null -> Text(if (list is OrderedList) "${(list.markerStartNumber ?: 1) + i}." else "•", Modifier.widthIn(min = 12.dp), style = body.merge(Digits), color = hc.mutedFg)
                else -> Icon(if (done) Icons.Outlined.CheckBox else Icons.Outlined.CheckBoxOutlineBlank, if (done) "Done" else "Not done", Modifier.padding(top = 3.dp).size(16.dp), tint = hc.mutedFg)
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) { Blocks(item, look) }
        }
    }
}

@Composable
private fun CodeBox(code: String) = Text(
    code.trimEnd(), Modifier.fillMaxWidth().clip(RoundedCornerShape(8.dp)).background(hc.muted).horizontalScroll(rememberScrollState()).padding(10.dp),
    fontFamily = FontFamily.Monospace, fontSize = 13.sp, lineHeight = 18.sp, color = hc.fg, softWrap = false,
)

@Composable
private fun Table(t: TableBlock, look: Look) {
    val rows = t.children().flatMap { part -> part.children().map { it.children().filterIsInstance<TableCell>() to (part is TableHead) } }
    val n = rows.maxOfOrNull { it.first.size } ?: return
    // A column is as wide as its longest cell needs, within reason: cells wrap past that.
    val widths = (0 until n).map { c -> (rows.maxOf { r -> r.first.getOrNull(c)?.let { plain(it).length } ?: 0 } * 8 + 24).coerceIn(56, 220).dp }
    Column(Modifier.horizontalScroll(rememberScrollState()).clip(RoundedCornerShape(8.dp)).border(1.dp, hc.border, RoundedCornerShape(8.dp))) {
        rows.forEachIndexed { i, (cells, head) ->
            if (i > 0) Box(Modifier.width(widths.reduce { a, b -> a + b }).height(1.dp).background(hc.border))
            Row(Modifier.background(if (head) hc.muted else Color.Transparent)) {
                widths.forEachIndexed { c, w ->
                    Box(Modifier.width(w).padding(horizontal = 10.dp, vertical = 6.dp)) {
                        cells.getOrNull(c)?.let { Inline(it, look, TextStyle(fontSize = 13.sp, lineHeight = 18.sp, fontWeight = if (head) FontWeight.SemiBold else null)) }
                    }
                }
            }
        }
    }
}

/** Text runs, with the pictures between them on their own lines. */
@Composable
private fun Inline(parent: Node, look: Look, style: TextStyle, modifier: Modifier = Modifier) {
    val open = rememberLinkOpener()
    val runs = remember(parent) {
        val out = mutableListOf<Any>()
        var run = mutableListOf<Node>()
        for (n in parent.children()) {
            // Pictures from elsewhere show as links: loading them would tell their host who read the text.
            if (n is Image && n.destination.startsWith("/") && !n.destination.startsWith("//")) {
                if (run.isNotEmpty()) out.add(run)
                run = mutableListOf()
                out += n
            } else run += n
        }
        if (run.any { it !is SoftLineBreak }) out.add(run)
        out
    }
    val link = SpanStyle(color = hc.fg, textDecoration = TextDecoration.Underline)
    val chip = SpanStyle(background = hc.accent, fontWeight = FontWeight.Medium, color = hc.fg)
    val code = SpanStyle(fontFamily = FontFamily.Monospace, background = hc.accent, fontSize = 13.sp)
    runs.forEach { r ->
        if (r is Image) return@forEach Picture(r.destination, plain(r), Modifier.widthIn(max = 420.dp).heightIn(max = 320.dp).clip(RoundedCornerShape(8.dp)), zoom = true)
        @Suppress("UNCHECKED_CAST")
        val nodes = r as List<Node>
        val s = remember(nodes, look, link, open) {
            buildAnnotatedString { nodes.forEachIndexed { i, n -> write(n, look, link, chip, code, open, first = i == 0) } }
        }
        if (s.isNotBlank()) Text(s, modifier, style = style, color = look.color)
    }
}

private fun AnnotatedString.Builder.write(n: Node, look: Look, link: SpanStyle, chip: SpanStyle, code: SpanStyle, open: (String) -> Unit, first: Boolean = false) {
    fun inside() = n.children().forEach { write(it, look, link, chip, code, open) }
    fun link(url: String, content: () -> Unit) = withLink(LinkAnnotation.Clickable(url, TextLinkStyles(link)) { open(url) }) { content() }
    when (n) {
        is org.commonmark.node.Text -> {
            val t = if (first && n.parent?.parent is ListItem) n.literal.replace(taskMark, "") else n.literal
            splitMentions(t, look.mentions).forEach { (s, mention) -> if (mention) withStyle(chip) { append(s) } else append(s) }
        }
        is Code -> withStyle(code) { append(n.literal) }
        is Emphasis -> withStyle(SpanStyle(fontStyle = FontStyle.Italic)) { inside() }
        is StrongEmphasis -> withStyle(SpanStyle(fontWeight = FontWeight.SemiBold)) { inside() }
        is Strikethrough -> withStyle(SpanStyle(textDecoration = TextDecoration.LineThrough)) { inside() }
        is Link -> link(n.destination) { inside() }
        is Image -> link(n.destination) { append(plain(n).ifEmpty { "Image" }) }
        is SoftLineBreak -> append(if (look.breaks) "\n" else " ")
        is HardLineBreak -> append("\n")
        is HtmlInline -> append(n.literal)
        else -> inside()
    }
}
