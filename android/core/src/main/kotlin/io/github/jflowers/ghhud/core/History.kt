package io.github.jflowers.ghhud.core

import io.github.jflowers.ghhud.api.v1.CheckoutActionKind
import io.github.jflowers.ghhud.api.v1.CheckoutEvent
import io.github.jflowers.ghhud.api.v1.CommentEvent
import io.github.jflowers.ghhud.api.v1.Run
import io.github.jflowers.ghhud.api.v1.Snapshot
import java.time.Instant

// The History list, worked out from a hub snapshot: every dispatch (the
// runs), everything else gh-hud did to the fleet's checkouts (actions
// asked for by hand, and the upkeep and reindex sweeps that changed
// something or failed), and the comment commands it posted as you, newest
// first, as one list. A port of the Mac's
// History.swift.

/** Which part of the history to show. */
public enum class HistoryScope(public val title: String) {
    ALL("All"),
    DISPATCHES("Dispatches"),
    CHECKOUTS("Checkouts"),
    COMMENTS("Comments"),
}

/** One thing that happened: a dispatch, or something done to a checkout. */
public data class HistoryRow(
    val id: String,
    /** "dispatch" for a run; "comment" for a comment command; else the checkout event's kind: "action", "upkeep", "reindex" or "launch". */
    val kind: String,
    /** The run's task ("ci"), the action ("pull", "discard"), or the sweep ("upkeep", "reindex"). */
    val what: String,
    /** The run's ref ("acme/r#12"), or the checkout ("acme@oak/r"). */
    val target: String,
    val machine: String, // "hub" for the hub's machine
    /** "you" (a dispatch or action you asked for) or "auto". */
    val by: String,
    val at: Instant?,
    /** How long it took (or has taken so far), in seconds. */
    val took: Double?,
    /** A run's status ("running", "left work"…); "ok" or "failed" for a checkout event; "posted" or "failed" for a comment. */
    val status: String,
    val tone: Tone,
    /** One line: why a run failed or what it said; a checkout event's outcome. */
    val detail: String,
    val run: Run?,
    val event: CheckoutEvent?,
    val comment: CommentEvent? = null,
) : ColumnFilterable {
    val isDispatch: Boolean get() = run != null

    /** The sort keys: newest first, then longest first. */
    val atKey: Double get() = SortKey.age(at)
    val tookKey: Double get() = SortKey.duration(took)
    val statusRank: Int get() = tone.rank

    override val filterColumns: List<String> get() = COLUMNS

    override fun filterValues(column: String): List<String> = when (column) {
        "kind" -> listOf(kind)
        "what" -> if (what.isEmpty()) emptyList() else listOf(what)
        "target" -> if (target.isEmpty()) emptyList() else listOf(target)
        "where" -> listOf(machine)
        "by" -> listOf(by)
        "status" -> if (status.isEmpty()) emptyList() else listOf(status)
        else -> emptyList()
    }

    public companion object {
        public val COLUMNS: List<String> = listOf("kind", "what", "target", "where", "by", "status")

        public fun of(r: Run, now: Instant = Instant.now()): HistoryRow {
            val end = if (r.hasFinishedAt()) r.finishedAt.instant else now
            return HistoryRow(
                id = "run:" + r.id,
                kind = "dispatch",
                what = r.task,
                target = r.ref,
                machine = r.machine.ifEmpty { "hub" },
                by = if (r.auto) "auto" else "you",
                at = if (r.hasStartedAt()) r.startedAt.instant else null,
                took = if (r.hasStartedAt()) maxOf(0.0, secondsBetween(r.startedAt.instant, end)) else null,
                status = if (r.status == "left-work") "left work" else r.status,
                tone = RunTag.tone(r.status),
                detail = HistoryList.firstLine(r.reason.ifEmpty { r.summary }),
                run = r,
                event = null,
            )
        }

        public fun of(e: CheckoutEvent): HistoryRow {
            val start = when {
                e.hasStarted() -> e.started.instant
                e.hasEnded() -> e.ended.instant
                else -> null
            }
            val ok = e.error.isEmpty()
            return HistoryRow(
                id = "co:${e.kind}:${e.machine}:${e.dir}:${start?.epochSecond ?: 0}",
                kind = e.kind,
                what = if (e.kind == "action") HistoryList.actionName(e.action) else e.kind,
                target = HistoryList.checkout(e),
                machine = e.machine.ifEmpty { "hub" },
                by = if (e.kind == "action") "you" else "auto",
                at = start,
                took = if (e.hasStarted() && e.hasEnded()) maxOf(0.0, secondsBetween(e.started.instant, e.ended.instant)) else null,
                status = if (ok) "ok" else "failed",
                tone = if (ok) Tone.GOOD else Tone.BAD,
                detail = HistoryList.firstLine(e.outcome.ifEmpty { e.error }),
                run = null,
                event = e,
            )
        }

        public fun of(c: CommentEvent): HistoryRow {
            val at = if (c.hasAt()) c.at.instant else null
            val ok = c.error.isEmpty()
            return HistoryRow(
                id = "cm:${c.name}:${c.ref}:${at?.epochSecond ?: 0}",
                kind = "comment",
                what = c.name,
                target = c.ref,
                machine = "hub", // posted through the hub's gh, as you
                // gh-hud posted it itself when it ran an epic's piece through fullsend.
                by = if (c.epic.isEmpty()) "you" else "auto",
                at = at,
                took = null,
                status = if (ok) "posted" else "failed",
                // A posted /fs-code whose issue GitHub wouldn't assign to you.
                tone = if (!ok) Tone.BAD else if (c.assignError.isEmpty()) Tone.GOOD else Tone.WARN,
                detail = HistoryList.firstLine(
                    if (!ok) c.error else if (c.assignError.isEmpty()) c.text else "not assigned to you: ${c.assignError}",
                ),
                run = null,
                event = null,
                comment = c,
            )
        }
    }
}

public object HistoryList {
    /** How far back the failure count looks, in seconds. */
    public const val RECENT_WINDOW: Long = 86400

    /**
     * The runs, checkout events and comments in scope, newest first; ties
     * (and rows without a time, last) keep the hub's order, runs first.
     */
    public fun rows(s: Snapshot, scope: HistoryScope = HistoryScope.ALL, now: Instant = Instant.now()): List<HistoryRow> {
        val all = buildList {
            if (scope == HistoryScope.ALL || scope == HistoryScope.DISPATCHES) s.runsList.forEach { add(HistoryRow.of(it, now)) }
            if (scope == HistoryScope.ALL || scope == HistoryScope.CHECKOUTS) s.checkoutHistoryList.forEach { add(HistoryRow.of(it)) }
            if (scope == HistoryScope.ALL || scope == HistoryScope.COMMENTS) s.commentHistoryList.forEach { add(HistoryRow.of(it)) }
        }
        val seen = HashMap<String, Int>()
        return all.sortedBy { it.atKey }.map { r ->
            // Every row's ID unique, as the Mac's table needs.
            val n = seen.getOrDefault(r.id, 0)
            seen[r.id] = n + 1
            if (n == 0) r else r.copy(id = "${r.id}#$n")
        }
    }

    /** What failed in the last day: the tab's count. */
    public fun failedRecently(s: Snapshot, now: Instant = Instant.now()): Int {
        val cutoff = now.minusSeconds(RECENT_WINDOW)
        return rows(s, now = now).count { it.tone == Tone.BAD && (it.at?.isAfter(cutoff) ?: false) }
    }

    /** The checkout an event names: "acme@oak/r", its dir when it has no workspace. */
    public fun checkout(e: CheckoutEvent): String {
        if (e.workspace.isEmpty()) return e.dir
        val repo = e.repo.split("/").last()
        return if (repo.isEmpty()) e.workspace else "${e.workspace}/$repo"
    }

    /** The action as the hub names it (dispatch.CheckoutAction). */
    public fun actionName(k: CheckoutActionKind): String = when (k) {
        CheckoutActionKind.CHECKOUT_ACTION_KIND_PULL -> "pull"
        CheckoutActionKind.CHECKOUT_ACTION_KIND_LEARNINGS -> "learnings"
        CheckoutActionKind.CHECKOUT_ACTION_KIND_SAVE -> "save"
        CheckoutActionKind.CHECKOUT_ACTION_KIND_UPKEEP -> "upkeep"
        CheckoutActionKind.CHECKOUT_ACTION_KIND_REINDEX -> "reindex"
        CheckoutActionKind.CHECKOUT_ACTION_KIND_DISCARD -> "discard"
        else -> "action"
    }

    internal fun firstLine(s: String): String =
        s.lineSequence().map { it.trim() }.firstOrNull { it.isNotEmpty() } ?: ""
}

/** The history list's orders. NEWEST is the list's own (newest first). */
public enum class HistorySort(public val label: String, private val key: ((HistoryRow) -> Comparable<*>)?) {
    NEWEST("Newest", null),
    STATUS("Status", { it.statusRank }),
    TOOK("Took", { it.tookKey }),
    ;

    @Suppress("UNCHECKED_CAST")
    public fun sort(rows: List<HistoryRow>, reversed: Boolean = false): List<HistoryRow> {
        val k = key ?: return if (reversed) rows.reversed() else rows
        val c = compareBy<HistoryRow> { k(it) as Comparable<Any> }
        return rows.sortedWith(if (reversed) c.reversed() else c)
    }
}

/** A history row's screen: its facts and what it did or left. */
public object HistoryDetail {
    /** "fix failed", "discard ok". */
    public fun headline(r: HistoryRow): Pair<String, Tone> {
        val status = r.run?.let { RunTag.words(it.status) }
            ?: if (r.tone == Tone.BAD) "failed" else if (r.comment != null) "posted" else "done"
        return "${r.what} $status" to r.tone
    }

    public fun facts(r: HistoryRow, now: Instant = Instant.now(), zone: java.time.ZoneId = java.time.ZoneId.systemDefault()): List<Fact> {
        r.run?.let { return AgentDetail.runFacts(it, r.took, now, zone) }
        r.comment?.let { c ->
            return listOfNotNull(
                Fact("what", "${c.name}, posted as you"),
                Fact("on", c.ref),
                if (c.epic.isNotEmpty()) Fact("for", "epic ${c.epic}, by gh-hud") else null,
                r.at?.let { Fact("posted", AgentDetail.whenText(it, now, zone)) },
                if (c.suggested) Fact("suggested", "its rule held when it was posted") else null,
            )
        }
        val e = r.event ?: return emptyList()
        return listOfNotNull(
            Fact("what", if (e.kind == "action") "${r.what}, asked for by you" else "${r.what} sweep"),
            Fact("where", "${r.machine}:${r.target}"),
            Fact("dir", e.dir),
            r.at?.let { Fact("started", AgentDetail.whenText(it, now, zone)) },
            r.took?.let { Fact("took", AgentList.duration(it)) },
        )
    }

    public fun lists(r: HistoryRow): List<FactList> {
        r.run?.let { run ->
            return listOfNotNull(
                if (run.reason.isNotEmpty()) FactList("Why", null, listOf(run.reason), Tone.BAD) else null,
                if (run.summary.isNotEmpty()) FactList("Final message", null, listOf(run.summary), null) else null,
                if (run.pushedCount > 0) FactList("Pushed", null, run.pushedList, null) else null,
                if (run.leftCount > 0) FactList("Left behind", null, run.leftList, Tone.WARN) else null,
            )
        }
        r.comment?.let { c ->
            return listOfNotNull(
                FactList("Posted", null, listOf(c.text), null),
                if (c.error.isNotEmpty()) FactList("Error", null, listOf(c.error), Tone.BAD) else null,
                if (c.assignError.isNotEmpty()) FactList("Not assigned to you", null, listOf(c.assignError), Tone.WARN) else null,
                if (c.url.isNotEmpty()) FactList("Comment", null, listOf(c.url), null) else null,
            )
        }
        val e = r.event ?: return emptyList()
        return listOfNotNull(
            if (e.error.isNotEmpty()) FactList("Error", null, listOf(e.error), Tone.BAD) else null,
            if (e.outcome.isNotEmpty()) FactList("Outcome", null, listOf(e.outcome), null) else null,
            if (e.didCount > 0) FactList("Did", null, e.didList, null) else null,
            if (e.leftCount > 0) FactList("Left", null, e.leftList, Tone.WARN) else null,
        )
    }
}
