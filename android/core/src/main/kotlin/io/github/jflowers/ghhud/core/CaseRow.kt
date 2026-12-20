package io.github.jflowers.ghhud.core

import io.github.jflowers.ghhud.api.v1.Case
import io.github.jflowers.ghhud.api.v1.CaseActionKind
import io.github.jflowers.ghhud.api.v1.Decision

/** Words on one line: runs of whitespace become one space. */
internal fun oneLine(s: String): String = s.split(Regex("\\s+")).filter { it.isNotEmpty() }.joinToString(" ")

/** A check failing on several of your PRs, and what the supervisor does about it. */
public data class CaseRow(
    val id: String,
    val title: String, // "acme/r lint", "acme/r#12 review threads"
    val scope: String, // "2 PRs, main too"; "" for review threads
    val status: String,
    val tone: Tone,
    /** The proposal's summary, on one line. */
    val summary: String,
    /** Set when a proposal waits for you. */
    val proposal: String?,
    /** The drafted replies a review_reply proposal posts, as you. */
    val replies: List<Reply> = emptyList(),
    /**
     * Executable steps the live escalated decision carries, in its order:
     * a chip each below the summary (#322, FR-011). Empty when it carries
     * none, which renders exactly as before the feature (FR-003, SC-004).
     */
    val actions: List<Action> = emptyList(),
) {
    /** A drafted reply to a review thread, under the comment it answers. */
    public data class Reply(val place: String, val author: String, val quote: String, val body: String)

    /**
     * One executable step a decision carries: what its chip says, and what
     * tapping it asks the hub for. index is the step's place in the
     * decision — ExecuteCaseAction's action_index; undoable marks the
     * undo-tier kinds (noop_push, dispatch), which run behind a ~5 s
     * cancel window once tapped (FR-010).
     */
    public data class Action(val index: Int, val label: String, val undoable: Boolean)

    val isReview: Boolean get() = id.startsWith("review_reply|")

    public companion object {
        public fun of(c: Case): CaseRow {
            val prs = c.facts.prsCount
            val review = c.kind == "review_reply"
            val fullsend = c.kind == "fullsend_pr"
            val waiting = c.hasProposal() && c.proposal.id.isNotEmpty() &&
                (c.proposal.status.isEmpty() || c.proposal.status == "pending")

            // The decision a tap can reach: the accepted one, and only while
            // no proposal waits — a waiting proposal answers with its own
            // Approve, and the hub refuses a tap against a decision it
            // hasn't accepted. Only escalate ever carries actions (the
            // hub's checkDecision keeps every other kind empty), so this
            // renders what it is given; it doesn't re-guard.
            val acts = if (!waiting && c.hasDecision()) c.decision.actionsList else emptyList()
            // A release or wrap-up action (a release_due case, #550, #558) is
            // the Mac app's: its release sheet and Wrap Up First…. The hub
            // never runs either as a case action, so neither gets a button
            // here. The others keep their index in the decision.
            val actions = acts.mapIndexedNotNull { i, a ->
                if (a.kind == CaseActionKind.CASE_ACTION_KIND_RELEASE ||
                    a.kind == CaseActionKind.CASE_ACTION_KIND_WRAP_UP
                ) {
                    return@mapIndexedNotNull null
                }
                Action(
                    index = i,
                    label = a.label,
                    undoable = a.kind == CaseActionKind.CASE_ACTION_KIND_NOOP_PUSH ||
                        a.kind == CaseActionKind.CASE_ACTION_KIND_DISPATCH,
                )
            }
            // The PRs the actions name, each once, first seen first — so the
            // owner sees what a tap touches before tapping (#322, FR-016);
            // with none named, the count the card has always shown.
            val actionPRs = acts.flatMap { it.prNumbersList }.distinct()
            val reach = if (actionPRs.isEmpty()) {
                "$prs PR" + (if (prs == 1) "" else "s")
            } else {
                val ns = actionPRs.joinToString(", ") { "#$it" }
                "${actionPRs.size} PR" + (if (actionPRs.size == 1) "" else "s") + " ($ns)"
            }

            val (status, tone) = when {
                waiting -> (if (review) "supervisor drafted " else "supervisor proposes ") + reason(c.proposal.decision) to Tone.WARN
                c.hasDecision() ->
                    reason(c.decision) + (if (c.decision.by.isEmpty()) "" else " (${c.decision.by})") to Tone.MUTED
                c.supervising -> (if (review) "supervisor drafting replies…" else "supervisor looking…") to Tone.PENDING
                else -> "needs you" to Tone.WARN
            }
            return CaseRow(
                id = c.id,
                title = when {
                    review -> "${c.repo}#${c.pr} review threads"
                    fullsend -> "${c.repo}#${c.pr} ${c.check}"
                    else -> "${c.repo} ${c.check}"
                },
                scope = if (review || fullsend) "" else reach + (if (c.facts.onBase) ", main too" else ""),
                status = status,
                tone = tone,
                summary = if (waiting) oneLine(c.proposal.decision.summary) else "",
                proposal = if (waiting) c.proposal.id else null,
                replies = if (waiting) {
                    c.proposal.decision.repliesList.map {
                        Reply(if (it.line > 0) "${it.path}:${it.line}" else it.path, it.author, oneLine(it.quote), it.body)
                    }
                } else {
                    emptyList()
                },
                actions = actions,
            )
        }

        internal fun reason(d: Decision): String = when (d.kind) {
            "answer" -> (if (d.repliesCount == 1) "1 reply" else "${d.repliesCount} replies") +
                (if (d.repliesList.firstOrNull()?.resolve == true) ", resolving their threads" else "") +
                (if (d.command.isNotEmpty()) ", then /fs-fix for the rest" else "")
            "link_fix" -> "fix in #${d.fixPr}"
            "command" -> "posting ${oneLine(d.command)} as you"
            else -> "escalated: " + oneLine(d.summary)
        }
    }
}
