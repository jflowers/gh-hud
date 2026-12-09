package io.github.jflowers.ghhud

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import io.github.jflowers.ghhud.core.AgentList
import io.github.jflowers.ghhud.core.ColumnFilter
import io.github.jflowers.ghhud.core.HistoryDetail
import io.github.jflowers.ghhud.core.HistoryList
import io.github.jflowers.ghhud.core.HistoryRow
import io.github.jflowers.ghhud.core.HistoryScope
import io.github.jflowers.ghhud.core.HistorySort
import io.github.jflowers.ghhud.core.ItemList
import io.github.jflowers.ghhud.core.Links
import io.github.jflowers.ghhud.core.TableFilter
import io.github.jflowers.ghhud.core.Tone
import io.github.jflowers.ghhud.core.filterChoices
import java.time.Instant

// The History tab of the Agents place: every dispatch and everything else
// gh-hud did to the fleet's checkouts, newest first (the Mac's History
// pane). A row opens its screen.

/** The History tab: scope chips, the search, and the list. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun HistoryTab(ui: Ui, view: AgentsView, ctl: AgentsControl, onOpen: (HistoryRow) -> Unit, now: Instant) {
    val s = ui.hub.snapshot
    val list = view.history
    val rows = remember(s, view.history, view.historyScope, now.epochSecond / 60) {
        val all = HistoryList.rows(s, view.historyScope, now)
        list.sort.sort(TableFilter.rows(all, HistoryRow.COLUMNS, list.query, list.kept), list.reversed)
    }
    fun history(change: (ListState<HistorySort>) -> ListState<HistorySort>) = ctl.updateAgents { it.copy(history = change(it.history)) }
    Row(Modifier.padding(horizontal = 12.dp), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        for (scope in HistoryScope.entries) {
            FilterChip(
                view.historyScope == scope,
                onClick = { ctl.updateAgents { it.copy(historyScope = scope) } },
                label = { Text(scope.title) },
                modifier = Modifier.testTag("scope:" + scope.name.lowercase()),
            )
        }
    }
    ListSearch(
        list.query, list.kept, "Search, or status:failed",
        onQuery = { q -> history { it.copy(query = q) } },
        onKeep = { history { it.keepTerms(HistoryRow.COLUMNS) } },
        onRemove = { f -> history { it.copy(kept = it.kept - f) } },
        onClear = { history { it.copy(kept = emptyList()) } },
    )
    PullToRefreshBox(isRefreshing = ui.refreshing, onRefresh = ctl::refreshAgents, modifier = Modifier.fillMaxSize()) {
        LazyColumn(Modifier.fillMaxSize().testTag("history")) {
            if (rows.isEmpty()) {
                item {
                    Text(
                        if (list.query.isNotEmpty() || list.kept.isNotEmpty()) "Nothing matches." else "Nothing yet: dispatches and checkout actions show here.",
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(24.dp).testTag("list-empty"),
                    )
                }
            }
            items(rows, key = { it.id }) { r ->
                HistoryRowView(r, now, onOpen = { onOpen(r) }, onFilter = { f -> history { it.adding(f) } })
                HorizontalDivider()
            }
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun HistoryRowView(r: HistoryRow, now: Instant, onOpen: () -> Unit, onFilter: (ColumnFilter) -> Unit) {
    var menu by remember { mutableStateOf(false) }
    Box {
        Row(
            Modifier.fillMaxWidth().combinedClickable(onClick = onOpen, onLongClick = { menu = true })
                .padding(horizontal = 16.dp, vertical = 10.dp).testTag("history:" + r.id),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text("●", color = r.tone.color(), modifier = Modifier.padding(end = 10.dp))
            Column(Modifier.weight(1f)) {
                Text("${r.what} · ${r.target}", style = MaterialTheme.typography.bodyLarge, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text(
                    listOf(r.kind, r.machine, "by ${r.by}").joinToString(" · "),
                    style = MaterialTheme.typography.bodySmall,
                    color = Tone.MUTED.color(),
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                val tail = listOfNotNull(r.status, r.took?.let { "took " + AgentList.duration(it) }).joinToString(" · ")
                Text(tail, style = MaterialTheme.typography.bodySmall, color = r.tone.color())
                if (r.detail.isNotEmpty()) {
                    Text(r.detail, style = MaterialTheme.typography.bodySmall, color = Tone.MUTED.color(), maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
            r.at?.let {
                Text(ItemList.age(it, now), style = MaterialTheme.typography.bodySmall, color = Tone.MUTED.color(),
                    modifier = Modifier.padding(start = 8.dp))
            }
        }
        FilterMenu(menu, r.filterChoices.filter { it.first != "target" }, onDismiss = { menu = false }, onFilter = onFilter)
    }
}

/**
 * One history row: a dispatch's outcome, or what an action or sweep did
 * to a checkout, and where to go from it: the item, the run's transcript,
 * or the checkout's own screen.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun HistoryScreen(
    row: HistoryRow?,
    items: ItemActions,
    onBack: () -> Unit,
    onTranscript: (runId: String, title: String) -> Unit = { _, _ -> },
    /** The checkout's screen, when the last Workspaces read lists it. */
    onWorkspace: (() -> Unit)? = null,
    now: Instant = Instant.now(),
) {
    Detail(row?.let { "${it.what} · ${it.target}" } ?: "History", onBack) {
        if (row == null) {
            Text("This is no longer in the hub's history.", modifier = Modifier.testTag("history-gone"))
            return@Detail
        }
        val (head, tone) = HistoryDetail.headline(row)
        Text(head, style = MaterialTheme.typography.titleLarge, color = tone.color(), modifier = Modifier.testTag("headline"))
        Text(row.target, style = MaterialTheme.typography.bodyMedium, color = Tone.MUTED.color())
        Column(Modifier.padding(vertical = 12.dp)) {
            for (f in HistoryDetail.facts(row, now)) FactRow(f.label, f.value)
        }
        for (l in HistoryDetail.lists(row)) FactLines(l)
        FlowRow(
            Modifier.padding(top = 12.dp),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            row.run?.let { run ->
                Links.forRef(run.ref)?.let { url ->
                    OutlinedButton(onClick = { items.open(url) }, modifier = Modifier.testTag("open")) { Text("Open ${run.ref}") }
                }
                if (run.sessionId.isNotEmpty()) {
                    OutlinedButton(onClick = { onTranscript(run.id, "${run.task} ${run.ref}") }, modifier = Modifier.testTag("transcript")) {
                        Text("Transcript")
                    }
                }
            }
            row.comment?.let { c ->
                if (c.url.isNotEmpty()) {
                    OutlinedButton(onClick = { items.open(c.url) }, modifier = Modifier.testTag("open-comment")) { Text("Open comment") }
                }
                Links.forRef(c.ref)?.let { url ->
                    OutlinedButton(onClick = { items.open(url) }, modifier = Modifier.testTag("open")) { Text("Open ${c.ref}") }
                }
            }
            onWorkspace?.let {
                OutlinedButton(onClick = it, modifier = Modifier.testTag("workspace")) { Text("Open checkout") }
            }
            val dir = row.event?.dir ?: row.run?.dir ?: ""
            if (dir.isNotEmpty()) OutlinedButton(onClick = { items.copy(dir) }) { Text("Copy directory") }
        }
    }
}
