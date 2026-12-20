package io.github.jflowers.ghhud.core

import com.google.protobuf.Timestamp
import io.github.jflowers.ghhud.api.v1.CheckoutActionKind
import io.github.jflowers.ghhud.api.v1.checkoutEvent
import io.github.jflowers.ghhud.api.v1.commentEvent
import io.github.jflowers.ghhud.api.v1.run as runPb
import io.github.jflowers.ghhud.api.v1.snapshot
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import java.time.Instant
import java.time.ZoneOffset

// The shared fixture (FixturesTest) checks the list against the Mac's; these
// cover what only the Android app shows: its sorts and the row's screen.
class HistoryTest {
    private val now = Instant.ofEpochSecond(10_000)
    private fun ts(s: Long) = Timestamp.newBuilder().setSeconds(s).build()

    private val snap = snapshot {
        runs += runPb {
            id = "r1"; task = "ci"; ref = "acme/r#3"; status = "failed"; reason = "tests fail\nmore"
            startedAt = ts(1_000); finishedAt = ts(1_600); auto = true; sessionId = "ses"
        }
        checkoutHistory += checkoutEvent {
            kind = "action"; action = CheckoutActionKind.CHECKOUT_ACTION_KIND_SAVE; machine = "chai"
            workspace = "acme@2"; repo = "acme/r"; dir = "/w/acme@2/r"; started = ts(2_000); ended = ts(2_030)
            outcome = "commit 2 file(s); draft PR https://github.com/acme/r/pull/9"; did += "draft PR https://github.com/acme/r/pull/9"
        }
        checkoutHistory += checkoutEvent {
            kind = "upkeep"; dir = "/w/acme@1/r"; workspace = "acme@1"; repo = "acme/r"; started = ts(500); ended = ts(505)
            outcome = "failed: fetch: timeout"; error = "fetch: timeout"; left += "behind by 3"
        }
    }

    @Test
    fun rowsAreNewestFirst() {
        val rows = HistoryList.rows(snap, now = now)
        assertEquals(listOf("save", "ci", "upkeep"), rows.map { it.what })
        assertEquals(listOf("you", "auto", "auto"), rows.map { it.by })
        assertEquals("tests fail", rows[1].detail)
        assertEquals(listOf("ci"), HistoryList.rows(snap, HistoryScope.DISPATCHES, now).map { it.what })
        assertEquals(2, HistoryList.failedRecently(snap, now))
        assertEquals(1, HistoryList.failedRecently(snap, Instant.ofEpochSecond(900 + HistoryList.RECENT_WINDOW)))
    }

    @Test
    fun sorts() {
        val rows = HistoryList.rows(snap, now = now)
        assertEquals(rows, HistorySort.NEWEST.sort(rows))
        assertEquals(listOf("upkeep", "ci", "save"), HistorySort.NEWEST.sort(rows, reversed = true).map { it.what })
        assertEquals(listOf("ci", "upkeep", "save"), HistorySort.STATUS.sort(rows).map { it.what })
        assertEquals(listOf("upkeep", "save", "ci"), HistorySort.TOOK.sort(rows).map { it.what })
    }

    @Test
    fun detail() {
        val (save, ci, upkeep) = HistoryList.rows(snap, now = now)
        assertEquals("save done" to Tone.GOOD, HistoryDetail.headline(save))
        assertEquals("ci failed" to Tone.BAD, HistoryDetail.headline(ci))
        val facts = HistoryDetail.facts(save, now, ZoneOffset.UTC).associate { it.label to it.value }
        assertEquals("save, asked for by you", facts["what"])
        assertEquals("chai:acme@2/r", facts["where"])
        assertEquals("30s", facts["took"])
        assertEquals(listOf("Outcome", "Did"), HistoryDetail.lists(save).map { it.title })
        assertEquals(listOf("Error", "Outcome", "Left"), HistoryDetail.lists(upkeep).map { it.title })
        assertEquals(listOf("Why"), HistoryDetail.lists(ci).map { it.title })
        assertNull(save.run)
    }

    @Test
    fun aCommentPostedForAnEpicIsGhHuds() {
        val s = snapshot {
            commentHistory += commentEvent { name = "fs-code"; ref = "acme/r#30"; text = "/fs-code"; at = ts(3_000); epic = "acme/r#29" }
            commentHistory += commentEvent { name = "fs-review"; ref = "acme/r#31"; text = "/fs-review"; at = ts(2_000) }
        }
        val (forEpic, mine) = HistoryList.rows(s, now = now)
        assertEquals("auto" to "you", forEpic.by to mine.by)
        val facts = HistoryDetail.facts(forEpic, now, ZoneOffset.UTC).associate { it.label to it.value }
        assertEquals("epic acme/r#29, by gh-hud", facts["for"])
        assertNull(HistoryDetail.facts(mine, now, ZoneOffset.UTC).firstOrNull { it.label == "for" })
    }

    @Test
    fun aPostedFsCodeWhoseIssueIsntYoursWarns() {
        val s = snapshot {
            commentHistory += commentEvent { name = "fs-code"; ref = "acme/r#30"; text = "/fs-code"; at = ts(3_000); assignError = "Resource not accessible" }
        }
        val row = HistoryList.rows(s, now = now).single()
        assertEquals("posted" to Tone.WARN, row.status to row.tone)
        assertEquals("not assigned to you: Resource not accessible", row.detail)
        assertEquals(listOf("Posted", "Not assigned to you"), HistoryDetail.lists(row).map { it.title })
    }
}
