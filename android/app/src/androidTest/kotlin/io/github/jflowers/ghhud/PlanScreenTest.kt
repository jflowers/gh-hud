package io.github.jflowers.ghhud

import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.test.hasTestTag
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.jflowers.ghhud.api.v1.CaseActionKind
import io.github.jflowers.ghhud.api.v1.Snapshot
import io.github.jflowers.ghhud.api.v1.caseAction
import io.github.jflowers.ghhud.api.v1.copy
import io.github.jflowers.ghhud.core.AgentChoice
import io.github.jflowers.ghhud.core.Answer
import io.github.jflowers.ghhud.core.Attention
import io.github.jflowers.ghhud.core.CaseRow
import io.github.jflowers.ghhud.core.EpicRow
import io.github.jflowers.ghhud.core.HubAddress
import io.github.jflowers.ghhud.core.HubState
import io.github.jflowers.ghhud.core.HubStatus
import io.github.jflowers.ghhud.core.ItemRow
import io.github.jflowers.ghhud.core.PlanItem
import io.github.jflowers.ghhud.core.TapOutcome
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith

/** Runs on a device: the Plan from the shared dashboard fixture, and what taps ask for. */
@RunWith(AndroidJUnit4::class)
class PlanScreenTest {
    @get:Rule
    val compose = createComposeRule()

    private val snap: Snapshot = InstrumentationRegistry.getInstrumentation().context.assets
        .open("dashboard.binpb").use { Snapshot.parseFrom(it) }

    private val asked = mutableListOf<String>()
    private val said = mutableListOf<String>()
    private val undoWords = mutableListOf<String>()

    // What a tapped case action's answer will be; tests change it to drive each tier.
    private var onTap: Answer<TapOutcome> = Answer.Ok(TapOutcome("ok", "Re-ran test (linux) on acme/api"))

    private val plan = object : PlanActions {
        private fun ok(what: String, say: String = what): Answer<String> { asked += what; return Answer.Ok(say) }
        override suspend fun enqueue(r: PlanItem) = ok("enqueue ${r.id}")
        override suspend fun move(r: PlanItem, by: Long) = ok("move ${r.id} $by", "")
        override suspend fun unqueue(r: PlanItem) = ok("unqueue ${r.id}")
        override suspend fun approve(c: CaseRow) = ok("approve case ${c.proposal}")
        override suspend fun reject(c: CaseRow): Answer<String> { asked += "reject case ${c.proposal}"; return Answer.No("refused") }

        // A tapped case action's answer comes back from the tap: what the hub said, and on which status.
        override suspend fun tap(c: CaseRow, a: CaseRow.Action): Answer<TapOutcome> { asked += "tap ${c.id} ${a.index}"; return onTap }
        override suspend fun cancel(c: CaseRow, a: CaseRow.Action) = ok("cancel ${c.id} ${a.index}", "Cancelled noop_push on acme/api — nothing ran")
        override suspend fun approve(e: EpicRow) = ok("approve epic ${e.ref} ${e.planToApprove}")
        override suspend fun reread(e: EpicRow) = ok("reread ${e.ref}")
        override suspend fun drop(e: EpicRow) = ok("drop ${e.ref}")
        override suspend fun finish(e: EpicRow) = ok("finish ${e.ref} ${e.planToFinish}")
        override suspend fun settle(r: EpicRow.Replan, approve: Boolean) = ok("settle ${r.id} $approve")
        override suspend fun clearGate(epic: String, piece: String) = ok("clear $epic $piece")
        override suspend fun enroll(target: String): Answer<String> {
            asked += "enroll $target"
            return if (target == "bad") Answer.No("not an issue") else Answer.Ok("Enrolled $target")
        }
    }
    private val items = object : ItemActions {
        override fun open(url: String) { asked += "open $url" }
        override fun copy(text: String) { asked += "copy $text" }
        override suspend fun choices(row: ItemRow, queue: Boolean): Answer<List<AgentChoice>> = Answer.Ok(emptyList())
        override suspend fun run(row: ItemRow, c: AgentChoice, queue: Boolean): Answer<String> = Answer.Ok("")
        override suspend fun recheck(row: ItemRow): Answer<String> = Answer.Ok("")
    }

    /**
     * The shared fixture's escalated case, given two executable actions to
     * carry: the chip #322 renders, and the PRs they touch widen the card.
     */
    private fun snapWithActions(): Snapshot {
        val at = snap.casesList.indexOfFirst { it.id == "shared_failure|acme/api|test" }
        return snap.copy {
            cases[at] = cases[at].copy {
                decision = decision.copy {
                    actions += caseAction {
                        kind = CaseActionKind.CASE_ACTION_KIND_RERUN_WORKFLOW
                        label = "Re-run test (linux)"
                        repo = "acme/api"
                        runId = 9001
                        prNumbers += 70
                    }
                    actions += caseAction {
                        kind = CaseActionKind.CASE_ACTION_KIND_NOOP_PUSH
                        label = "Push an empty commit"
                        repo = "acme/api"
                        prNumbers += 70
                    }
                }
            }
        }
    }

    private fun show(
        dispatch: Boolean = true,
        snap: Snapshot = this.snap,
        undo: SayUndo = { words, cancel -> undoWords += words; cancel() },
    ) {
        val s = snap.toBuilder().setDispatch(dispatch).build()
        val ui = Ui(HubAddress("https://hub"), HubState(HubStatus.Connected, s, Attention.of(s)))
        compose.setContent { MaterialTheme { PlanScreen(ui, plan, items, say = { t, bad -> said += "$t bad=$bad" }, undo, refresh = {}) } }
    }

    private fun scrollTo(tag: String) = compose.onNodeWithTag("plan").performScrollToNode(hasTestTag(tag))

    @Test
    fun casesAndEpics() {
        show()
        compose.onNodeWithTag("plan-summary").assertTextEquals("4 start next · slots chai 1/2, local 0/1, oak —")
        compose.onNodeWithTag("approve-case:shared_failure|acme/widgets|lint").performClick()
        compose.onNodeWithTag("reject-case:shared_failure|acme/widgets|lint").performClick()
        compose.waitUntil(5_000) { said.size == 2 }
        assertEquals(listOf("approve case p1", "reject case p1"), asked)
        assertEquals("refused bad=true", said[1])

        asked.clear()
        scrollTo("approve-epic:acme/api#90")
        // What the plan changed since its last approval sits above Approve;
        // a stale plan shows none until it's reread.
        compose.onNodeWithTag("changes:acme/api#90").assertExists()
        compose.onNodeWithText("± #91 waits on nothing (was #92)").assertExists()
        compose.onNodeWithTag("changes:acme/api#95").assertDoesNotExist()
        compose.onNodeWithTag("approve-epic:acme/api#90").performClick()
        scrollTo("clear:acme/widgets#63")
        compose.onNodeWithTag("clear:acme/widgets#63").performClick()
        compose.waitUntil(5_000) { asked.size == 2 }
        assertEquals(listOf("approve epic acme/api#90 plan-90", "clear acme/widgets#60 acme/widgets#63"), asked)
    }

    @Test
    fun droppingAnEpicAsksFirst() {
        show()
        scrollTo("epic-menu:acme/docs#7")
        compose.onNodeWithTag("epic-menu:acme/docs#7").performClick()
        compose.onNodeWithTag("drop:acme/docs#7").performClick()
        compose.onNodeWithText("Stop following acme/docs#7?").assertIsDisplayed()
        assertEquals(emptyList<String>(), asked)
        compose.onNodeWithTag("drop-confirm").performClick()
        compose.waitUntil(5_000) { asked.isNotEmpty() }
        assertEquals(listOf("drop acme/docs#7"), asked)
    }

    @Test
    fun yourQueue() {
        show()
        scrollTo("up:fix|acme/api#70")
        compose.onNodeWithTag("plan-status:fix|acme/api#70", useUnmergedTree = true).assertTextEquals("no free slot on oak")
        compose.onNodeWithTag("up:fix|acme/api#70").performClick()
        compose.waitUntil(5_000) { asked.isNotEmpty() }
        compose.onNodeWithTag("plan-row:fix|acme/api#70").performClick()
        compose.onNodeWithTag("unqueue:fix|acme/api#70").performClick()
        scrollTo("plan-row:fix|acme/api#71")
        compose.onNodeWithTag("plan-row:fix|acme/api#71").performClick()
        compose.onNodeWithTag("enqueue:fix|acme/api#71").performClick()
        compose.waitUntil(5_000) { asked.size == 3 }
        assertEquals(listOf("move fix|acme/api#70 -1", "unqueue fix|acme/api#70", "enqueue fix|acme/api#71"), asked)
        assertEquals(listOf("unqueue fix|acme/api#70 bad=false", "enqueue fix|acme/api#71 bad=false"), said)
    }

    @Test
    fun enrollsAnEpic() {
        show()
        compose.onNodeWithTag("enroll").performClick()
        compose.onNodeWithTag("enroll-target").performTextReplacement("bad")
        compose.onNodeWithTag("enroll-go").performClick()
        compose.waitUntil(5_000) { asked.isNotEmpty() }
        compose.onNodeWithTag("enroll-error").assertTextEquals("not an issue")
        compose.onNodeWithTag("enroll-target").performTextReplacement("acme/docs#8")
        compose.onNodeWithTag("enroll-go").performClick()
        compose.waitUntil(5_000) { said.isNotEmpty() }
        assertEquals(listOf("Enrolled acme/docs#8 bad=false"), said)
    }

    @Test
    fun readOnlyWithoutDispatch() {
        show(dispatch = false)
        compose.onNodeWithTag("off").assertTextEquals("Dispatch is off on the hub")
        compose.onNodeWithTag("enroll").assertIsNotEnabled()
        compose.onNodeWithTag("approve-case:shared_failure|acme/widgets|lint").assertIsNotEnabled()
    }

    @Test
    fun actionsRenderAsChipsBelowTheSummary() {
        show(snap = snapWithActions())
        scrollTo("case-action:shared_failure|acme/api|test:0")
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:0").assertTextEquals("Re-run test (linux)")
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:1").assertTextEquals("Push an empty commit")
        // The actions' PRs widen the card, so the owner sees what a tap touches (#322, FR-016).
        compose.onNodeWithText("  1 PR (#70)").assertExists()
        // No other case grows chips: this one is still undecided.
        compose.onNodeWithTag("case-action:shared_failure|acme/api|build:0").assertDoesNotExist()
    }

    @Test
    fun casesWithoutActionsShowNoChipStrip() {
        show() // the shared fixture as-is: no case carries actions
        scrollTo("case:shared_failure|acme/api|test")
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:0").assertDoesNotExist()
        // The escalated card keeps the scope line it has always shown (SC-004).
        compose.onNodeWithText("  1 PR").assertExists()
    }

    @Test
    fun chipsAreOffWhenDispatchIsOff() {
        show(dispatch = false, snap = snapWithActions())
        scrollTo("case-action:shared_failure|acme/api|test:0")
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:0").assertIsNotEnabled()
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:1").assertIsNotEnabled()
    }

    @Test
    fun aChipTapRunsItsActionAndTheUndoTierOffersItsCancel() {
        show(snap = snapWithActions())
        // An immediate-tier action runs when tapped: the hub's sentence is
        // said as good news, and no undo affordance is offered (#322).
        scrollTo("case-action:shared_failure|acme/api|test:0")
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:0").performClick()
        compose.waitUntil(5_000) { said.size == 1 }
        assertEquals(listOf("tap shared_failure|acme/api|test 0"), asked)
        assertEquals("Re-ran test (linux) on acme/api bad=false", said[0])
        assertEquals(emptyList<String>(), undoWords)

        // A superseded tap ran nothing — the case moved on — so its words
        // are said as bad news, still with no affordance to offer.
        onTap = Answer.Ok(TapOutcome("superseded", "noop_push on acme/api: the case changed since the supervisor looked — nothing ran"))
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:1").performClick()
        compose.waitUntil(5_000) { said.size == 2 }
        assertEquals("noop_push on acme/api: the case changed since the supervisor looked — nothing ran bad=true", said[1])
        assertEquals(emptyList<String>(), undoWords)

        // The undo tier answers pending_undo: the snackbar's Undo — the
        // window's cancel affordance — carries the hub's words, and pressing
        // it cancels while the window stands (FR-010, FR-011, SC-006).
        onTap = Answer.Ok(TapOutcome("pending_undo", "noop_push on acme/api runs when its ~5 s undo window closes — cancel it in time"))
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:1").performClick()
        compose.waitUntil(5_000) { "cancel shared_failure|acme/api|test 1" in asked }
        assertEquals(
            listOf("noop_push on acme/api runs when its ~5 s undo window closes — cancel it in time"),
            undoWords,
        )
        compose.waitUntil(5_000) { said.size == 3 }
        assertEquals("Cancelled noop_push on acme/api — nothing ran bad=false", said[2])
        assertEquals(
            listOf(
                "tap shared_failure|acme/api|test 0",
                "tap shared_failure|acme/api|test 1",
                "tap shared_failure|acme/api|test 1",
                "cancel shared_failure|acme/api|test 1",
            ),
            asked,
        )

        // A tap the hub refuses to run — first-tap-wins (FR-019) — is said
        // as bad news, its guard's words arriving verbatim.
        onTap = Answer.No("Can't run \"Push an empty commit\" on acme/api test: already in flight")
        compose.onNodeWithTag("case-action:shared_failure|acme/api|test:1").performClick()
        compose.waitUntil(5_000) { said.size == 4 }
        assertEquals("Can't run \"Push an empty commit\" on acme/api test: already in flight bad=true", said[3])
        assertEquals(1, undoWords.size)
    }
}
