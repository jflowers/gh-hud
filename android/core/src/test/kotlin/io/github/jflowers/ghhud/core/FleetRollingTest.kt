package io.github.jflowers.ghhud.core

import io.github.jflowers.ghhud.api.v1.FleetCommit
import io.github.jflowers.ghhud.api.v1.FleetMachine
import io.github.jflowers.ghhud.api.v1.FleetRolling
import io.github.jflowers.ghhud.api.v1.FleetSnapshot
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** What a rollout rolls out, and why a machine drains: the Mac's checks. */
class FleetRollingTest {
    @Test
    fun rolling() {
        assertNull(FleetList.rolling(FleetSnapshot.getDefaultInstance()))
        val commit = FleetCommit.newBuilder().setShort("ccc").setSubject("mise: bump dewey").build()
        val pending = FleetRolling.newBuilder().setBaseShort("aaa").addCommits(commit).setPending(true).build()
        val f = FleetSnapshot.newBuilder().setActive(true).setRolling(pending).build()
        assertEquals(Rolling("Rolling out 1 commit from aaa", "", listOf("ccc mise: bump dewey"), "Summarizing…", emptyList()),
            FleetList.rolling(f))
        val done = pending.toBuilder().setPending(false).setSummary("Moves dewey on.").setMore(2).build()
        val r = FleetList.rolling(f.toBuilder().setActive(false).setRolling(done).build())!!
        assertEquals("Rolled out 3 commits from aaa", r.headline)
        assertEquals("Moves dewey on.", r.summary)
        assertEquals("", r.note)
        assertEquals(listOf("ccc mise: bump dewey", "… 2 more"), r.commits)
    }

    @Test
    fun drains() {
        val draining = FleetMachine.newBuilder().setName("chai").setState("draining").setDrainWhy("changes dot_config/x").build()
        val f = FleetSnapshot.newBuilder().addMachines(draining).build()
        assertEquals(listOf("chai drains: changes dot_config/x"), FleetList.drains(f))
        assertEquals("changes dot_config/x", FleetRow.of(draining, "", emptyList()).drainWhy)
        val applying = draining.toBuilder().setState("applying").setNoDrain(true).build()
        assertEquals("", FleetRow.of(applying, "", emptyList()).drainWhy)
        assertEquals("applying (pins)", FleetRow.of(applying, "", emptyList()).stateText)
    }
}
