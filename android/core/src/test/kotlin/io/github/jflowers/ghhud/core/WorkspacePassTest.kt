package io.github.jflowers.ghhud.core

import io.github.jflowers.ghhud.api.v1.checkoutHealth
import io.github.jflowers.ghhud.api.v1.snapshot
import io.github.jflowers.ghhud.api.v1.upkeepResult
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** The machine-wide upkeep passes are Workspaces rows too, never ready. */
class WorkspacePassTest {
    private val overlays = checkoutHealth {
        machine = "lap1"; workspace = "overlays"; dir = "~/Projects/github/*/.uf/*"; unmanaged = true
        ahead = -1; behind = -1
        lastUpkeep = upkeepResult {
            did += "fast-forward fullsend-ai/.uf/agents by 21"
            left += "fullsend-ai@x/.uf/agents: on wip, not main"
        }
    }
    private val current = checkoutHealth { workspace = "overlays"; dir = "/h/*/.uf/*"; unmanaged = true; ahead = -1; behind = -1 }
    private val syncing = checkoutHealth { machine = "lap2"; workspace = "overlays"; dir = "~/g/*/.uf/*"; unmanaged = true; upkeeping = true }
    private val removal = checkoutHealth {
        machine = "lap1"; workspace = "unmanaged"; dir = "~/Projects/github"; unmanaged = true
        lastUpkeep = upkeepResult {
            report = true
            did += "remove Opencode-DCP, jflowers/x"
            error = "kept, work found nowhere else: jflowers/y"
        }
    }
    private val snap = snapshot { workspaces += listOf(overlays, current, syncing, removal) }

    @Test
    fun rows() {
        val rows = WorkspaceList.rows(snap)
        assertEquals(listOf("1 overlay(s) left", "overlays current", "syncing overlays", "kept work"), rows.map { it.state })
        assertEquals(listOf(Tone.WARN, Tone.MUTED, Tone.PENDING, Tone.WARN), rows.map { it.tone })
        assertTrue(rows.all { !it.ready && it.sync == "—" && it.notes.isEmpty() })
        assertEquals(listOf("every overlay", "every overlay", "every overlay", "what isn't the fleet's"), rows.map { it.repo })
        assertEquals(0, WorkspaceList.ready(snap))
        assertTrue(WorkspaceActions.actions(overlays).isEmpty())
    }

    @Test
    fun detail() {
        val rows = WorkspaceList.rows(snap)
        val ov = WorkspaceDetail.lists(rows[0])
        assertEquals(listOf("Did", "Left as they are"), ov.map { it.title })
        assertEquals(listOf("fullsend-ai@x/.uf/agents: on wip, not main"), ov[1].lines)
        assertEquals(listOf("overlays"), WorkspaceDetail.facts(rows[1]).map { it.label })
        val rm = WorkspaceDetail.lists(rows[3])
        assertEquals(listOf("Would remove", "Kept"), rm.map { it.title })
        assertEquals(listOf("Opencode-DCP", "jflowers/x"), rm[0].lines)
        assertTrue(WorkspaceDetail.sentence(rows[0]).startsWith("1 overlay(s) left. Upkeep fast-forwards every overlay"))
    }
}
