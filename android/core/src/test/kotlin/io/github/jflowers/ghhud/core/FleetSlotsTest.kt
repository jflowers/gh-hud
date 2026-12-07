package io.github.jflowers.ghhud.core

import io.github.jflowers.ghhud.api.v1.FleetMachine
import io.github.jflowers.ghhud.api.v1.MachineUsage
import io.github.jflowers.ghhud.api.v1.snapshot
import org.junit.Assert.assertEquals
import org.junit.Test

/** A machine's slots: counts while it answers, else why it takes no dispatch. */
class FleetSlotsTest {
    private fun usage(name: String, ok: Boolean = false, role: String = "", off: Boolean = false): MachineUsage =
        MachineUsage.newBuilder().setName(name).setOk(ok).setUsed(1).setMax(2).setRole(role).setOff(off).build()

    private val hub = usage("hub", ok = true, role = "agents")
    private val lap2 = usage("lap2", role = "agents", off = true)
    private val mini1 = usage("mini1", role = "services")
    private val oak = usage("oak") // an unreachable machine, or a hub older than roles

    @Test
    fun slotsSayWhyAMachineTakesNoDispatch() {
        assertEquals(listOf("1/2", "off", "services", "—"), listOf(hub, lap2, mini1, oak).map(FleetList::slots))
    }

    @Test
    fun fleetRowsAndThePlanSummaryUseThem() {
        val machines = listOf("hub", "lap2", "mini1", "oak", "elm").map { FleetMachine.newBuilder().setName(it).setState("current").build() }
        val rows = machines.map { FleetRow.of(it, "", listOf(hub, lap2, mini1, oak)) }
        assertEquals(listOf("1/2", "off", "services", "—", "—"), rows.map { it.slots })
        assertEquals(listOf(1, -1, -1, -1, -1), rows.map { it.slotsUsed })

        val s = snapshot { usage += listOf(hub, lap2, mini1, oak) }
        assertEquals("0 start next · slots hub 1/2, lap2 off, mini1 services, oak —", PlanList.summary(s))
    }
}
