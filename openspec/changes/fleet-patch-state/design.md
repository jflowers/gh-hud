# Design

## Context

#259 asked for patch state per machine in the fleet view,
hud_status and hud_attention; #608 shipped it and its review found
the tests that should have pinned the behavior. This change is the
retroactive spec: it records the shipped design — as hardened by
the review feedback on this branch — so the next change has
something to modify instead of a blank page.

## Goals

- Name what the patch-state capability promises, layer by layer.
- Map every promise to the test that pins it.
- Record the semantics of a failed read, so nobody has to read
  patchstate.go to learn them.

## Non-Goals

- Changing any runtime behavior — the code is settled.
- Replacing vmalert as the source of threshold truth.
- Covering the mac gate or the hub's own update agent.

## Decisions

### D1: A failed first read is unknown, not healthy

machineState.patchReadOK (internal/fleet/fleet.go) records whether
this hub run has ever read a machine's metrics successfully. Until
one does, a failed read mints PatchState{Pending: -1, Security: -1,
MacOS: -1} with the failure reason and a "patch metrics unread:"
concern, so a dead exporter renders "unread: curl: (7) …" instead
of zero pending updates. The -1 sentinels match what a never-read
machine already carried; consumers already treat negative counts as
not-yet-known.

### D2: A failed later read keeps the last good one

The error path clones the prior PatchState, keeps its counts, stamps
Read with the failed attempt, and swaps the unread concern in. The
summary appends "unread: …" to whatever else it says — it used to
drop the reason whenever any other part existed, which is the bug
the review caught at patchstate.go's Summary.

### D3: Read means "last read attempt"

Read used to mean "last successful read"; it now stamps failures
too, with Err carrying why. The distinction matters only to the
summary, which consults Err directly; the wire keeps its
nil-on-zero-Read rule, and a hub that has attempted a read always
has a non-zero Read.

### D4: Threshold concerns run on first-seen clocks in fleet.json

Each condition (security, reboot, macos, held) starts a clock when
first seen and becomes a concern once held past its rule's "for" —
7d, 3d, 7d, 7d, mirroring vmalert. The clocks persist in
fleet.json across hub restarts and clear when the condition clears,
so a flapping exporter cannot reset an aging concern by going quiet
for a read.

### D5: Options.PatchEvery is the test seam

Run reads patch metrics on a ticker of its own, so a slow machine
never holds up a rollout step. Options.PatchEvery (0 = the default
15m) lets a test drive Run with a 5ms cadence, so the wiring is
tested by running the real loop rather than reaching into
internals.

## Risks / Trade-offs

- Documenting the -1 sentinels makes them contract. That is the
  point — they are load-bearing in every consumer that checks for
  unknown counts.
- patchReadOK does not persist: after a hub restart, a failed first
  read mints unknown again. That is correct — the hub's memory of a
  good read died with the process; only the threshold clocks
  persist.

## Migration Plan

None — additive documentation of shipped behavior.
