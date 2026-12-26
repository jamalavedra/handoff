package app.handoff

import androidx.compose.foundation.layout.*
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.*
import androidx.compose.material3.Icon
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp

// What an agent did for a message (web/src/components/activity-trail.tsx): one line that opens to every step.

private fun icon(s: ActivityStep) = when {
    s.error != null -> Icons.Outlined.ErrorOutline
    s.type == "thought" -> Icons.Outlined.Lightbulb
    s.type == "lookup" -> Icons.Outlined.Public
    s.tool == "search_tasks" -> Icons.Outlined.Search
    s.tool == "create_tasks" -> Icons.Outlined.Add
    s.type == "write" -> Icons.Outlined.Edit
    else -> Icons.Outlined.Check
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun Steps(steps: List<ActivityStep>) = Column(Modifier.padding(start = 4.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
    val nav = LocalNav.current
    steps.forEach { s ->
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Icon(icon(s), null, Modifier.padding(top = 2.dp).size(14.dp), tint = if (s.error != null) hc.amber.fg else hc.mutedFg)
            Column {
                Small(stepLine(s))
                s.error?.let { Small(it, color = hc.amber.fg) }
                if (s.tool != "search_tasks" && s.tasks.isNotEmpty()) FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    s.tasks.forEach { t -> Chip(t.title.ifEmpty { t.id }, { nav.go(Screen.Task(t.id)) }, outlined = true) }
                }
            }
        }
    }
}

@Composable
fun Trail(steps: List<ActivityStep>) {
    if (steps.isEmpty()) return
    var open by rememberSaveable { mutableStateOf(false) }
    val s = summary(steps)
    Column {
        Row(
            Modifier.heightIn(min = 32.dp).press { open = !open }, verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Icon(Icons.Outlined.AutoAwesome, null, Modifier.size(14.dp), tint = hc.mutedFg)
            Small(s.headline, weight = FontWeight.Medium, maxLines = 1, modifier = Modifier.weight(1f, fill = false))
            Small("· ${s.label}${if (s.failed > 0) " · ${s.failed} failed" else ""}", maxLines = 1)
            Icon(if (open) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore, if (open) "Hide steps" else "Show steps", Modifier.size(16.dp), tint = hc.mutedFg)
        }
        if (open) Steps(steps)
    }
}

/** An agent at work on a task or a turn, until it replies. */
@Composable
fun LiveTrail(t: Trail?, fallback: Member?) {
    val steps = t?.steps.orEmpty()
    val agent = t?.agent ?: fallback ?: Member("agent", "The agent", "agent")
    Row(Modifier.padding(vertical = 8.dp), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
        Avatar(agent, 32)
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Small("${agent.name} is working on it…", weight = FontWeight.Medium)
            Steps(steps)
        }
    }
}
