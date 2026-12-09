package io.github.jflowers.ghhud.core

import io.github.jflowers.ghhud.api.v1.CommentChoice
import io.github.jflowers.ghhud.api.v1.ItemKind
import io.github.jflowers.ghhud.api.v1.Run
import java.time.ZoneId
import java.time.format.DateTimeFormatter

// The commands on an item: start an agent, add one to your queue, re-check
// its last run. The hub does the work; these say how it went, in the Mac's
// words (macos/Sources/GHHud/ItemCommands.swift).

/**
 * An agent task you can pick for an item. suggested: the item's state
 * calls for it (only told apart for an item you named).
 */
public data class AgentChoice(val task: String, val target: String, val cmd: String = "", val suggested: Boolean = false) {
    val id: String get() = "$task|$target"
}

/** An issue or PR you named, as the hub found it. */
public data class NamedItem(val url: String, val ref: String, val title: String, val isPR: Boolean) {
    /** "PR owner/repo#N · title". */
    val line: String get() = (if (isPR) "PR " else "Issue ") + "$ref · $title"
}

public object ItemCommands {
    /** Why commands are off, if they are: no hub, or the hub says so. */
    public fun off(state: HubState): String? =
        if (state.status != HubStatus.Connected) "Not connected to the hub" else ItemList.commandsOff(state.snapshot)

    /** The tasks to offer: where one can start now, or what can be queued. */
    public suspend fun choices(hub: HubConnection, row: ItemRow, queue: Boolean): Answer<List<AgentChoice>> {
        if (queue) {
            return when (val a = hub.queueChoices(row.id)) {
                is Answer.No -> Answer.No("Can't queue: ${a.why}")
                is Answer.Ok ->
                    if (a.value.isEmpty()) {
                        Answer.No("No agent tasks to queue for this item.")
                    } else {
                        Answer.Ok(a.value.map { AgentChoice(it, "your queue") })
                    }
            }
        }
        return when (val a = hub.menuChoices(row.id)) {
            is Answer.No -> Answer.No("The agent menu failed: ${a.why}")
            is Answer.Ok ->
                if (a.value.choicesCount == 0) {
                    Answer.No(
                        nothingCanStart(
                            row.ref,
                            a.value.why,
                            "no agent task fits it, or no checkout of ${row.repo} is free",
                        ),
                    )
                } else {
                    Answer.Ok(a.value.choicesList.map { AgentChoice(it.task, it.target, it.cmd) })
                }
        }
    }

    /** Starts or queues a choice; the answer is what to say. */
    public suspend fun run(hub: HubConnection, row: ItemRow, c: AgentChoice, queue: Boolean, zone: ZoneId = ZoneId.systemDefault()): Answer<String> {
        if (queue) {
            return when (val a = hub.enqueue(c.task, row.id)) {
                is Answer.No -> a
                is Answer.Ok -> Answer.Ok("Queued ${c.task} for ${row.ref}, number ${a.value} in your queue")
            }
        }
        return start(hub, row.id, row.ref, c, zone)
    }

    /**
     * Asks the hub to start c on an item. The hub answers once it has the
     * request and does the starting: it tries at once, then every minute,
     * until the task starts or an hour has passed, and says how it went
     * in notices. When the call is cut off the hub may not have the
     * request; asking again is safe, since a start already asked for
     * stays one start.
     */
    private suspend fun start(hub: HubConnection, url: String, ref: String, c: AgentChoice, zone: ZoneId): Answer<String> =
        when (val a = hub.start(c.task, url)) {
            is Answer.Ok -> Answer.Ok(
                "Starting ${c.task} on $ref. The hub keeps trying until ${clock.withZone(zone).format(a.value)}; " +
                    "Agents shows it once it starts.",
            )
            is Answer.No ->
                if (!a.unsure) a else Answer.No("${a.why}, so it may not have the request. Starting again is safe.", unsure = true)
        }

    private val clock = DateTimeFormatter.ofPattern("HH:mm")

    /**
     * Asks the hub about an issue or PR you name (a GitHub URL or
     * owner/repo#N): what it is, and every task that can start on it.
     */
    public suspend fun lookUp(hub: HubConnection, text: String): Answer<Pair<NamedItem, List<AgentChoice>>> {
        val ref = text.trim()
        if (ref.isEmpty()) return Answer.No("Name an issue or PR")
        return when (val a = hub.itemChoices(ref)) {
            is Answer.No -> a
            is Answer.Ok -> {
                val it = a.value.item
                val named = NamedItem(it.url, "${it.repo}#${it.num}", it.title, it.kind == ItemKind.ITEM_KIND_PR)
                if (a.value.choicesCount == 0) {
                    Answer.No(
                        nothingCanStart(
                            named.ref,
                            a.value.why,
                            "no checkout of ${it.repo} is free, or a person handles it (human-gate)",
                        ),
                    )
                } else {
                    Answer.Ok(named to a.value.choicesList.map { c -> AgentChoice(c.task, c.target, c.cmd, c.suggested) })
                }
            }
        }
    }

    /**
     * The comment commands (slash commands posted as you, such as
     * fullsend's /fs-* and /ok-to-test) that apply to an item, suggested
     * first; none when the hub can't say.
     */
    public suspend fun comments(hub: HubConnection, ref: String): List<CommentChoice> =
        when (val a = hub.commentChoices(ref)) {
            is Answer.Ok -> a.value
            is Answer.No -> emptyList()
        }

    /** Posts a comment command as you; the answer is what to say. */
    public suspend fun post(hub: HubConnection, url: String, ref: String, c: CommentChoice): Answer<String> =
        when (val a = hub.postComment(c.name, url)) {
            is Answer.Ok -> Answer.Ok("Posted ${a.value.text} on $ref")
            is Answer.No -> a
        }

    /** Starts a choice on an item you named; the answer is what to say. */
    public suspend fun run(hub: HubConnection, item: NamedItem, c: AgentChoice, zone: ZoneId = ZoneId.systemDefault()): Answer<String> =
        start(hub, item.url, item.ref, c, zone)

    /**
     * The first GitHub issue or PR link in shared text (a browser shares
     * "title https://…"), or null.
     */
    public fun sharedLink(text: String): String? = itemLink.find(text)?.value

    private val itemLink = Regex("""https?://(www\.)?github\.com/[\w.-]+/[\w.-]+/(pull|issues)/[1-9]\d*\S*""")

    /** Reads the item's last run's outcome again; the answer is what to say. */
    public suspend fun recheck(hub: HubConnection, row: ItemRow): Answer<String> {
        val run = row.latestRun ?: return Answer.No("No run to re-check")
        return when (val a = hub.reinspect(run.id)) {
            is Answer.No -> Answer.No("Can't re-check ${run.task} on ${row.ref}: ${a.why}")
            is Answer.Ok -> Answer.Ok("Re-checked ${run.task} on ${row.ref}: ${outcome(a.value)}")
        }
    }

    /** A run's outcome in words, with its summary. */
    public fun outcome(r: Run): String {
        val words = RunTag.words(r.status)
        return if (r.summary.isEmpty()) words else "$words — ${r.summary}"
    }

    /**
     * Says why nothing can start on ref: the hub's reason, or, from a hub
     * too old to give one, the likely causes.
     */
    internal fun nothingCanStart(ref: String, why: String, guess: String): String =
        "Nothing can start on $ref now: ${why.ifEmpty { guess }}."
}
