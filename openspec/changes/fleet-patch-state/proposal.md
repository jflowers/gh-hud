# Proposal

## Why

Issue #259 asked the fleet hub to track each machine's patch state;
PR #608 shipped it — internal/fleet/patchstate.go reads every
machine's exporter on a cadence of its own, thresholds mirror
vmalert's alert rules, and the state surfaces in the fleet view,
hud_status and hud_attention. The work landed without an OpenSpec
change, so the capability's coverage strategy lived nowhere a
reviewer could find it. @uf-divisor's review of #608 (finding 16)
called that out as the umbrella gap behind the concrete misses: two
of the four threshold arms untested (patchstate_test.go), no test
starting Coordinator.Run to see patch metrics read (fleet.go), and
the patch row unpinned in the fleet and rollout views.

The review's feedback has since been applied on this branch — a
failed read no longer renders healthy, the mac and held arms are
pinned, the patch row is pinned in both views, and Run's patch
cadence has a test seam. What is still missing is the map: which
layer promises what, and where each promise is pinned. This change
adds that map retroactively, for the capability as it now stands.

## What Changes

- **Establishes the fleet-patch-state capability**
  (specs/fleet-patch-state/spec.md) with five requirements: the read
  cadence, the failed-first-read semantics, the failed-later-read
  semantics, the threshold clocks, and the surfaces the state
  reaches — each with pinning scenarios.
- **Records the design decisions** the review forced into the open:
  unknown counts on a failed first read, the unread suffix appended
  to (not replacing) the summary, Read meaning "last read attempt",
  and the Options.PatchEvery seam.
- **Maps every promise to its test**, across the layers: unit
  (patchstate.go thresholds and summary matrix), integration
  (Coordinator.Run wiring), view (fleet view patch row, rollout MCP
  and CLI), and wire (proto round-trip, hud_status/hud_attention
  routing).

Not changing: vmalert's own alerting (the thresholds mirror it, they
do not replace it), the mac gate's patchRank (Sorting.swift), ±Inf
handling in parseSample, read buffering in readPatchStates, the
hud_attention fleet-routing generalization, and patchstate's CRAP
coverage — those came out of the same review as filed issues for
their owners to take, not quietly folded into this change.

## Capabilities

### New Capabilities

- `specs/fleet-patch-state/spec.md` — the hub's per-machine patch
  state: how it is read, what a failed read means, what the summary
  says, when thresholds become concerns, and where the state
  travels.

### Modified Capabilities

None.

## Impact

- **Code**: None. The capability shipped in #608 and the review
  feedback landed on this branch (34e9b42, 126a64d); this change is
  specification only.
- **Behavior**: None beyond what the review feedback already
  changed: a failed first read now renders unknown rather than
  healthy, and the unread reason stays visible next to the rest of
  the summary.
- **Tests**: Every scenario below names the test that pins it; all
  exist and pass as of this change.
- **Out of scope**: The hub's own patch state, the macOS menu-bar
  gate, and vmalert parity beyond the four mirrored thresholds.

## Constitution Alignment

### I. Autonomous Collaboration

**Assessment**: PASS — this change records decisions the review
forced into the open rather than leaving them tribal, so the next
agent modifying patch state inherits a written contract instead of
reverse-engineering patchstate.go.

### II. Composability First

**Assessment**: PASS — the capability composes with its consumers
(the fleet view, the rollout view, MCP, the proto wire) behind
PatchState and its summary string; the spec documents the contract
each consumer relies on, including the -1 sentinels and
nil-on-zero-Read.

### III. Observable Quality

**Assessment**: PASS — the spec maps every requirement to the test
that pins it, which is precisely the observability of quality the
missing change was faulted for lacking.

### IV. Testability

**Assessment**: PASS — the review's concrete misses (threshold arms,
Run wiring, view rows) became tests before this spec was written;
the scenarios reference existing, passing tests, including the
Options.PatchEvery seam that makes Run's cadence testable.

### V. Security by Default

**Assessment**: PASS — a failed read now reports unknown counts and
an unread concern instead of rendering a machine as patched and
healthy, so a broken exporter cannot silently hide patch state.
