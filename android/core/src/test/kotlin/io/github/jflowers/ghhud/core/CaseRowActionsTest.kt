package io.github.jflowers.ghhud.core

import io.github.jflowers.ghhud.api.v1.CaseActionKind
import io.github.jflowers.ghhud.api.v1.case
import io.github.jflowers.ghhud.api.v1.caseAction
import io.github.jflowers.ghhud.api.v1.caseFacts
import io.github.jflowers.ghhud.api.v1.decision
import io.github.jflowers.ghhud.api.v1.proposal
import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * The executable actions an escalated decision carries (#322): one chip
 * each below the case summary (FR-011), the PRs they touch named on the
 * card (FR-016), and none while a proposal waits or a decision carries
 * none — which renders as before (FR-003, SC-004).
 */
class CaseRowActionsTest {
    @Test
    fun anEscalatedDecisionShowsItsActionsAsChips() {
        val c = case {
            id = "shared_failure|acme/api|ci"
            kind = "shared_failure"
            repo = "acme/api"
            check = "ci"
            facts = caseFacts { prs += 40; prs += 41; onBase = true }
            decision = decision {
                kind = "escalate"
                summary = "The go cache poisoned the run."
                by = "hud-supervisor"
                actions += caseAction {
                    kind = CaseActionKind.CASE_ACTION_KIND_RERUN_WORKFLOW
                    label = "Re-run ci (linux)"
                    repo = "acme/api"
                    runId = 123
                    prNumbers += 41
                    prNumbers += 40
                }
                actions += caseAction {
                    kind = CaseActionKind.CASE_ACTION_KIND_POST_COMMENT
                    label = "Post /ok-to-test"
                    repo = "acme/api"
                    comment = "/ok-to-test"
                    prNumbers += 40
                }
                actions += caseAction {
                    kind = CaseActionKind.CASE_ACTION_KIND_NOOP_PUSH
                    label = "Push an empty commit"
                    repo = "acme/api"
                    prNumbers += 41
                }
            }
        }
        val row = CaseRow.of(c)
        assertEquals(
            listOf(
                CaseRow.Action(0, "Re-run ci (linux)", undoable = false),
                CaseRow.Action(1, "Post /ok-to-test", undoable = false),
                CaseRow.Action(2, "Push an empty commit", undoable = true),
            ),
            row.actions,
        )
        // The summary stays the status line it always was; the chips go
        // below it. The actions' PRs, each once and first seen first,
        // widen the scope so the owner sees what a tap touches (#41
        // first: decision order, not numeric).
        assertEquals("escalated: The go cache poisoned the run. (hud-supervisor)", row.status)
        assertEquals(Tone.MUTED, row.tone)
        assertEquals("2 PRs (#41, #40), main too", row.scope)
        assertEquals("", row.summary)
        assertEquals(null, row.proposal)
    }

    @Test
    fun onlyUndoTierKindsMarkTheirChipsUndoable() {
        val c = case {
            id = "shared_failure|acme/api|ci"
            kind = "shared_failure"
            repo = "acme/api"
            check = "ci"
            facts = caseFacts { prs += 40 }
            decision = decision {
                kind = "escalate"
                summary = "Try them in order."
                by = "hud-supervisor"
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_RERUN_WORKFLOW; label = "Re-run workflow"; repo = "acme/api" }
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_RERUN_CHECK; label = "Re-run check"; repo = "acme/api" }
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_REINSPECT; label = "Re-read the PRs"; repo = "acme/api" }
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_POST_COMMENT; label = "Post comment"; repo = "acme/api" }
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_NOOP_PUSH; label = "Push empty commit"; repo = "acme/api" }
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_DISPATCH; label = "Start an agent"; repo = "acme/api" }
            }
        }
        assertEquals(
            listOf(false, false, false, false, true, true),
            CaseRow.of(c).actions.map { it.undoable },
        )
    }

    @Test
    fun aReleaseActionGetsNoChipAndTheOthersKeepTheirIndex() {
        // #550: the hub never runs a release action; it's cut from the Mac
        // app's release sheet.
        val c = case {
            id = "release_due|acme/api|v1.2.0"
            kind = "release_due"
            repo = "acme/api"
            check = "v1.2.0"
            decision = decision {
                kind = "escalate"
                summary = "Release v1.3.0 now: the features are done"
                by = "hud-supervisor"
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_WRAP_UP; label = "Wrap Up First…"; repo = "acme/api"; tag = "v1.3.0"; prNumbers += 12L }
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_RELEASE; label = "Cut Release v1.3.0…"; repo = "acme/api"; tag = "v1.3.0" }
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_REINSPECT; label = "Re-read the PRs"; repo = "acme/api" }
            }
        }
        assertEquals(listOf(2 to "Re-read the PRs"), CaseRow.of(c).actions.map { it.index to it.label })
    }

    @Test
    fun aCaseWithoutActionsRendersAsBefore() {
        // The dashboard fixture's escalated case, exactly: no actions, so
        // no chips — and the card's words unchanged (SC-004).
        val c = case {
            id = "shared_failure|acme/api|test"
            kind = "shared_failure"
            repo = "acme/api"
            check = "test"
            facts = caseFacts { prs += 70 }
            decision = decision {
                kind = "escalate"
                summary = "Needs a\nhuman"
                by = "supervisor"
            }
        }
        val row = CaseRow.of(c)
        assertEquals(emptyList<CaseRow.Action>(), row.actions)
        assertEquals("acme/api test", row.title)
        assertEquals("1 PR", row.scope)
        assertEquals("escalated: Needs a human (supervisor)", row.status)
        assertEquals(Tone.MUTED, row.tone)
    }

    @Test
    fun aWaitingProposalShowsNoChips() {
        // Cases can hold a live decision and a pending proposal at once;
        // the proposal's Approve is the affordance while it waits, and no
        // tap can reach a decision the hub hasn't accepted — so neither
        // list turns into chips.
        val c = case {
            id = "shared_failure|acme/api|ci"
            kind = "shared_failure"
            repo = "acme/api"
            check = "ci"
            facts = caseFacts { prs += 40 }
            decision = decision {
                kind = "escalate"
                summary = "Old take."
                by = "hud-supervisor"
                actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_RERUN_WORKFLOW; label = "Re-run ci"; repo = "acme/api" }
            }
            proposal = proposal {
                id = "p9"
                status = "pending"
                decision = decision {
                    kind = "escalate"
                    summary = "Newer plan."
                    actions += caseAction { kind = CaseActionKind.CASE_ACTION_KIND_POST_COMMENT; label = "Post /ok-to-test"; repo = "acme/api" }
                }
            }
        }
        val row = CaseRow.of(c)
        assertEquals(emptyList<CaseRow.Action>(), row.actions)
        assertEquals("p9", row.proposal)
        assertEquals("Newer plan.", row.summary)
        assertEquals("supervisor proposes escalated: Newer plan.", row.status)
    }
}
