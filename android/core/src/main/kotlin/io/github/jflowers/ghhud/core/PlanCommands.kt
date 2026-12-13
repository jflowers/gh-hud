package io.github.jflowers.ghhud.core

// The Plan's commands: your queue, cases, epics and their gates. The hub
// does the work; these say how it went, in the Mac's words
// (macos/Sources/GHHud/PlanPane.swift). An answer of "" has nothing to say.

/**
 * What the hub answered about a tapped case action (#322, FR-014): its
 * human-readable sentence, and its status — "ok" (it ran), "pending_undo"
 * (the ~5 s undo window stands, FR-010), "superseded" (the case moved on;
 * nothing ran) or "error" (it failed; the sentence says why). "cancelled"
 * never appears here: only the cancel command answers with it.
 */
public data class TapOutcome(val status: String, val result: String)

public class PlanCommands(private val hub: HubConnection) {
    private fun <T> say(a: Answer<T>, ok: (T) -> String, no: (String) -> String): Answer<String> = when (a) {
        is Answer.Ok -> Answer.Ok(ok(a.value))
        is Answer.No -> Answer.No(no(a.why))
    }

    private fun why(s: String?): Answer<Unit> = if (s == null) Answer.Ok(Unit) else Answer.No(s)

    /** Queues an auto row's task. */
    public suspend fun enqueue(r: PlanItem): Answer<String> = say(
        hub.enqueue(r.task, r.item.url),
        { "Queued ${r.task} for ${r.ref}, number $it in your queue" },
        { "Can't queue ${r.task} for ${r.ref}: $it" },
    )

    /** Moves a queued task earlier (negative) or later; says nothing when it works. */
    public suspend fun move(r: PlanItem, by: Long): Answer<String> =
        say(hub.moveQueued(r.task, r.ref, by), { "" }, { "Can't move ${r.task} ${r.ref}: $it" })

    public suspend fun unqueue(r: PlanItem): Answer<String> = say(
        hub.unqueue(r.task, r.ref),
        { "Took ${r.task} ${r.ref} off your queue" },
        { "Can't unqueue ${r.task} ${r.ref}: $it" },
    )

    public suspend fun approve(c: CaseRow): Answer<String> {
        val id = c.proposal ?: return Answer.No("Nothing to approve for ${c.title}")
        val done = if (c.isReview) {
            "Posted ${if (c.replies.size == 1) "1 reply" else "${c.replies.size} replies"} to ${c.title} as you"
        } else {
            "Approved: ${c.summary}"
        }
        return say(why(hub.approve(Approval.Proposal(id))), { done }, {
            "Can't approve the proposal for ${c.title}: $it"
        })
    }

    public suspend fun reject(c: CaseRow): Answer<String> {
        val id = c.proposal ?: return Answer.No("Nothing to reject for ${c.title}")
        return say(why(hub.reject(Approval.Proposal(id))), { "Rejected; ${c.title} stays with you" }, {
            "Can't reject the proposal for ${c.title}: $it"
        })
    }

    public suspend fun approve(e: EpicRow): Answer<String> {
        val plan = e.planToApprove ?: return Answer.No("No plan of ${e.ref} waits for you")
        return say(why(hub.approve(Approval.Epic(e.ref, plan))), { e.budgetToGrant?.let { "Approved ${e.ref} again: $it more runs" } ?: "Approved the plan for ${e.ref}" }, {
            "Can't approve the plan for ${e.ref}: $it"
        })
    }

    public suspend fun reread(e: EpicRow): Answer<String> =
        say(hub.rereadEpic(e.ref), { "Reading ${e.ref} again" }, { "Can't reread ${e.ref}: $it" })

    public suspend fun finish(e: EpicRow): Answer<String> {
        val plan = e.planToFinish ?: return Answer.No("${e.ref} isn't finished")
        return say(hub.finishEpic(e.ref, plan), { "Posted the summary and closed ${e.ref}" }, { "Can't finish ${e.ref}: $it" })
    }

    /** Approves or rejects a change the supervisor proposed to an epic's plan. */
    public suspend fun settle(r: EpicRow.Replan, approve: Boolean): Answer<String> =
        if (approve) {
            say(why(hub.approve(Approval.Proposal(r.id))), { "Done on GitHub: ${r.what}" }, { "Can't approve the change: $it" })
        } else {
            say(why(hub.reject(Approval.Proposal(r.id))), { "Rejected: ${r.what}" }, { "Can't reject the change: $it" })
        }

    public suspend fun drop(e: EpicRow): Answer<String> =
        say(hub.dropEpic(e.ref), { "Dropped ${e.ref}" }, { "Can't drop ${e.ref}: $it" })

    public suspend fun clearGate(epic: String, piece: String): Answer<String> = say(
        why(hub.approve(Approval.Gate(epic, piece))),
        { "Cleared the gate on $piece" },
        { "Can't clear the gate on $piece: $it" },
    )

    /** Enrolls an epic: an issue URL or owner/repo#N. */
    public suspend fun enroll(target: String): Answer<String> =
        say(hub.enrollEpic(target.trim()), { "Enrolled $it; its plan shows here once it's read" }, { it })

    /**
     * Runs the executable step a case's chip names, on your tap alone
     * (#322, FR-009). The hub's sentence comes back verbatim with the
     * status it ended on — the undo affordance hangs off "pending_undo"
     * only, and the window it opens is the hub's alone, so no client
     * clock ever guesses at it (FR-010).
     */
    public suspend fun tap(c: CaseRow, a: CaseRow.Action): Answer<TapOutcome> =
        when (val r = hub.executeCaseAction(c.id, a.index)) {
            is Answer.Ok -> Answer.Ok(TapOutcome(r.value.status, r.value.result))
            is Answer.No -> Answer.No("Can't run \"${a.label}\" on ${c.title}: ${r.why}", r.unsure)
        }

    /**
     * Cancels a tapped undo-tier action while its window stands (#322,
     * FR-010): the hub's words for the cancelled step, or for why the
     * cancel missed (the window had already closed, and it ran).
     */
    public suspend fun cancel(c: CaseRow, a: CaseRow.Action): Answer<String> =
        when (val r = hub.cancelPendingAction(c.id, a.index)) {
            is Answer.Ok -> when (r.value.status) {
                "cancelled" -> Answer.Ok(r.value.result)
                else -> Answer.No(r.value.result)
            }
            is Answer.No -> Answer.No("Can't cancel \"${a.label}\" on ${c.title}: ${r.why}", r.unsure)
        }
}
