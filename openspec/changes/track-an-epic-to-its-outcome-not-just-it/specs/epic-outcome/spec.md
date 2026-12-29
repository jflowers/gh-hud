# Spec Delta

## Requirement Numbering

- `epic-outcome-FR-001` … `epic-outcome-FR-006` are allocated by this
  change.
- `epic-outcome-FR-007` … `epic-outcome-FR-020` are reserved for
  future requirements in this capability.
- No sibling capability governs this behavior: `openspec/specs/` is
  empty, so nothing is modified or removed here. Wrap-up epics (a
  release piece closed by its own release) are out of scope and
  untouched.

## Purpose

Epics track their work past the last merge when their owner says the
work isn't done at the merge — released or rolled out — and stay open,
visible and escalating until that outcome holds. The wait reads what
the hub already fetched, so it costs no GitHub budget, and what can't
be checked waits, saying so: unknown is never mistaken for done.
Cutting a release stays with the owner in every path, wrap-up epics
behave as they always did, and one hub-wide stall knob — not per-epic
knobs — decides when a wait escalates.

## ADDED Requirements

### Requirement: An epic states how far gh-hud tracks it past the merges

`epic-outcome-FR-001`

A plan MUST state its outcome: `merged` (the default when absent,
ending at the merges), `released` (a release of the repo published
after the pieces must be out) or `rolled-out` (that release's rollout
must be done too). The planner MUST read it from the epic's text,
proposing `released` or `rolled-out` only when the text says the work
isn't done at the merge — a rollout, a ship, an announce. The outcome
MUST be trimmed, and the plan MUST be refused when the outcome isn't
one of the three values or is over 64 characters, without echoing the
refused value. The outcome MUST be part of the plan's identity when it
isn't `merged`, and MUST NOT change a `merged` plan's identity.

#### Scenario: An absent outcome means merged

- **GIVEN** a planner answer carrying no `outcome`
- **WHEN** the plan is built
- **THEN** its outcome is `merged` and its plan ID is what it always
  was, so no approval is asked again for work already tracked

#### Scenario: The planner infers the outcome from the epic's text

- **GIVEN** an epic whose text never says the work outlives the merges
- **WHEN** the planner answers
- **THEN** the outcome is `merged`
- **WHEN** the epic's text says a rollout, a ship or an announce
- **THEN** the outcome is `released`, or `rolled-out` when the text
  makes the rollout part of the work

#### Scenario: A released outcome is part of the plan's identity

- **GIVEN** a planner answer carrying `"outcome": "released"`
- **WHEN** the plan is built
- **THEN** the plan carries outcome `released` and its ID includes
  `outcome released`, so widening the outcome asks for approval again

#### Scenario: The outcome is trimmed and validated

- **GIVEN** an answer carrying `"outcome": " released "` or `""`
- **WHEN** the plan is built
- **THEN** the outcome is trimmed, and empty means `merged`; the check
  accepts `merged`, `released` and `rolled-out` only, refusing any
  other value, including the same word in different case

#### Scenario: A bad outcome is refused

- **GIVEN** an answer carrying `"outcome": "shipped"`
- **WHEN** the plan is built
- **THEN** it fails with `isn't one of merged, released, or
  rolled-out`

#### Scenario: An oversized outcome is refused without echoing

- **GIVEN** an answer carrying an outcome over 64 characters
- **WHEN** the plan is built
- **THEN** it fails with `the outcome is over 64 characters`, and the
  refused value appears in no error, plan ID or log

#### Scenario: Plan IDs stay stable for merged

- **GIVEN** a `merged` plan whose nodes and rules haven't changed
- **WHEN** outcomes arrive and the plan is reread
- **THEN** its plan ID is unchanged, so no approval is asked again

### Requirement: A finished epic whose outcome doesn't hold yet stays open

`epic-outcome-FR-002`

When every piece of an epic is `done` or `dropped`, the epic MUST
record the moment its pieces finished, and MUST finish — drafting its
summary, ready for you to close it — only when its outcome holds.
While the outcome doesn't hold, it MUST stay open with `Complete`
unset, carrying what it waits on and since when in `WaitsOn` and
`WaitingSince`. The pieces-done stamp MUST be written once and never
moved while the epic waits; if the stamp is lost, the next check MUST
stamp it again and measure the wait against the new stamp, so a lost
state never closes an epic. The wait's clock MUST keep its episode: a
wait that moves — a release wait becoming a rollout wait — keeps the
clock it started with, and only a wait that clears and later returns
starts a new clock.

#### Scenario: A merged outcome finishes at the pieces

- **GIVEN** an epic whose every piece is `done` or `dropped` and whose
  outcome is `merged`
- **WHEN** the epic is checked
- **THEN** its outcome holds: nothing is waited on, the finish summary
  is drafted and the epic is ready to close

#### Scenario: A released outcome waits, then finishes

- **GIVEN** an epic whose every piece is finished and whose outcome is
  `released`
- **WHEN** no release of the repo postdates the pieces
- **THEN** the epic stays open: `Complete` stays unset, `WaitsOn` and
  `WaitingSince` are set
- **WHEN** a release postdates the pieces
- **THEN** the wait clears, the summary is drafted and the epic is
  ready to close

#### Scenario: The pieces-done stamp anchors the release

- **GIVEN** a finished, waiting epic
- **WHEN** the epic is checked again and again
- **THEN** the pieces-done stamp never moves while the epic waits, and
  the release is measured against it: a release that predates the
  pieces doesn't hold the outcome

#### Scenario: A lost stamp re-anchors forward

- **GIVEN** a finished, waiting epic whose state was lost, as after a
  restart
- **WHEN** the next check runs
- **THEN** the pieces are stamped again at that moment and the wait is
  measured against the new stamp; the epic stays open and never
  closes on lost state

#### Scenario: The wait keeps its episode

- **GIVEN** a finished epic waiting on a release since a moment in
  time
- **WHEN** the release lands and the wait becomes a rollout wait
- **THEN** the clock keeps the moment the wait started
- **WHEN** the wait clears and later returns
- **THEN** the clock starts at the return, not at the old episode

#### Scenario: An unfinished epic does not wait

- **GIVEN** an epic with a piece not yet `done` or `dropped`
- **WHEN** the epic is checked, whatever its outcome
- **THEN** no stamp, wait or finish exists: the finish state is empty

### Requirement: Outcome waits read what the hub already fetched, and unknown is never done

`epic-outcome-FR-003`

A wait MUST be checked against what the hub already fetched — the
releases snapshot for `released`, the toolkit's rollout snapshot for
`rolled-out` — so a wait costs no GitHub budget. `released` holds when
the repo's latest release postdates the pieces-done stamp;
`rolled-out` holds when that release's rollout is done too. What can't
be checked MUST keep the wait open, naming why, and MUST never be
mistaken for done.

#### Scenario: A repo the watcher doesn't watch

- **GIVEN** a finished epic whose outcome is `released` or
  `rolled-out`
- **WHEN** the repo has no entry in the releases snapshot
- **THEN** the epic stays open waiting on `a release of owner/repo
  (the releases watcher isn't watching it)`

#### Scenario: A release that predates the pieces

- **GIVEN** a finished, waiting epic and the repo's latest release
- **WHEN** the release's publish time doesn't postdate the pieces-done
  stamp, including when clocks skew
- **THEN** the epic stays open waiting on `a release of owner/repo
  (latest vX.Y.Z predates the pieces)`; the next release clears it

#### Scenario: The toolkit is off

- **GIVEN** a `rolled-out` epic whose release postdates the pieces
- **WHEN** no toolkit is running
- **THEN** the epic stays open waiting on `the rollout of vX.Y.Z (the
  toolkit is off)`

#### Scenario: Every rollout stage is named

- **GIVEN** a `rolled-out` epic whose release postdates the pieces
- **WHEN** the toolkit reports the rollout done
- **THEN** the outcome holds
- **WHEN** the rollout failed, was cancelled, or waits for your
  go-ahead
- **THEN** the epic stays open, and the wait names it: `the rollout of
  vX.Y.Z (its rollout failed)`, `(its rollout was cancelled)` or
  `(its rollout waits for your go-ahead)`
- **WHEN** the rollout is in any other stage
- **THEN** the wait names the stage: `the rollout of vX.Y.Z (its
  rollout is <stage>)`
- **WHEN** the tool's version has no rollout yet, or the repo isn't in
  the toolkit's manifest
- **THEN** the wait is `the rollout of vX.Y.Z (no rollout of it has
  run)` or `owner/repo isn't in the toolkit's manifest`

#### Scenario: Release tags match the toolkit bare

- **GIVEN** a release tagged `v1.2.3` and a toolkit rollout of `1.2.3`
- **WHEN** the rollout is checked
- **THEN** they match: the `v` isn't part of the comparison

#### Scenario: A released outcome holds without a rollout

- **GIVEN** a `released` epic whose release postdates the pieces
- **WHEN** no rollout of that release has run
- **THEN** the outcome holds; only `rolled-out` waits on the rollout

### Requirement: What a finished epic waits on is visible

`epic-outcome-FR-004`

A waiting epic MUST show its wait where you already look. The progress
comment MUST carry `**Waiting on <WaitsOn>** — since <clock>. The
epic closes when its outcome holds.`, the clock in the hub's
`Jan 2, 15:04` form, and without the `— since` when no clock is known.
Everything in the wait is data, never formatting: identifiers MUST
render verbatim, with anything markdown-active escaped rather than
interpreted. The Plan tab MUST show `pieces done · waiting on
<WaitsOn> for <elapsed> · <done>/<total> done, [<running> running,
]<ready> ready, <in progress> in progress`. The docs MUST name each
uncheckable wait's remediation, so clearing one is config, not code:
the repo goes in the `[releases]` manifest, the toolkit gets its
`toolkit.toml`, and the wait clears on the next check once it can be
seen.

#### Scenario: The wait line is exact

- **GIVEN** a finished epic waiting on `a release of owner/repo` since
  a known moment
- **WHEN** the progress comment is rendered
- **THEN** it carries `**Waiting on a release of owner/repo** — since
  Jan 2, 09:30. The epic closes when its outcome holds.`
- **WHEN** the Plan tab is rendered
- **THEN** it shows `pieces done · waiting on a release of owner/repo
  for 48h · 3/3 done, 0 ready, 0 in progress`

#### Scenario: Identifiers render verbatim

- **GIVEN** a wait whose text carries markdown-active characters
- **WHEN** the progress comment is rendered
- **THEN** each active character is escaped, so the wait reads as text
  and never as formatting

#### Scenario: A wait without a clock

- **GIVEN** a finished epic waiting on something first seen at this
  check
- **WHEN** the progress comment is rendered
- **THEN** it carries `**Waiting on <WaitsOn>**. The epic closes when
  its outcome holds.` with no `— since`

#### Scenario: An uncheckable wait names its remediation

- **GIVEN** the README's Outcomes section
- **WHEN** a wait can't be checked
- **THEN** the docs say what clears it — the repo goes in the
  `[releases]` manifest, the toolkit gets its `toolkit.toml` — and
  that the wait clears on the next check once it can be seen

### Requirement: A stalled wait opens a case, and the stall is configured

`epic-outcome-FR-005`

A finished epic that has waited longer than `[epics] outcome_stall` —
a duration, default `72h`; `0` or below turns the case off — MUST
open an `epic_stall` case keyed by the epic, stamped with the wait,
its start and the next tag. gh-hud MUST answer the case itself, from
the first check: an applied escalation — `finished pieces have waited
<N>d on <WaitsOn>`, or `finished pieces have waited less than a day
on <WaitsOn>` under 24h — never a supervisor run. When the wait is on
a release and the releases watcher names a next tag, the case MUST
carry the `Cut Release <tag>` action, which the hub MUST refuse to
run, as it refuses every release action: the client opens the release
sheet, and cutting stays with the owner. A moved wait MUST re-stamp
the case with the new facts, and the case MUST clear when the wait
does. A stall value that can't be parsed MUST fall back to `72h` with
a load warning, and a value that turns the case off MUST warn too —
both as load warnings riding the hub snapshot's `ConfigWarnings`,
where clients show config problems.

#### Scenario: The stall threshold

- **GIVEN** `[epics] outcome_stall = "72h"` and a finished epic
  waiting since a moment in time
- **WHEN** the wait has run 71h
- **THEN** no case is open
- **WHEN** it reaches 72h
- **THEN** a case `epic_stall|owner/repo|epic #N` is open, stamped
  with the wait, its start and the next tag

#### Scenario: gh-hud answers its own case

- **GIVEN** an open `epic_stall` case
- **WHEN** the plan is rebuilt
- **THEN** the case's answer is filed by gh-hud itself as applied from
  the start, with the exact wait summary, and no supervisor is started
  for it; the plan shows its answer as the case's decision

#### Scenario: A moved wait re-stamps the case

- **GIVEN** an open stall case and a wait that moved — the release
  landed and the wait became a rollout
- **WHEN** the case is rebuilt
- **THEN** the stamp carries the new wait, its start and the next tag,
  the old proposal is dropped and a fresh one is filed

#### Scenario: The wait ends, the case clears

- **GIVEN** an open stall case
- **WHEN** the outcome holds — the release postdates the pieces, the
  rollout is done
- **THEN** the wait clears on the next status check and the plan
  rebuild drops the case

#### Scenario: The release action stays with the owner

- **GIVEN** a stall case carrying a `Cut Release vX.Y.Z` action
- **WHEN** it is run
- **THEN** the hub refuses it, as it refuses every release action; the
  client opens the release sheet

#### Scenario: The stall is configured in one place

- **GIVEN** `outcome_stall` set to `""`, `"1h"`, `"48h"`, `"0s"`,
  `"0"`, `"-1h"` or `"bogus"`
- **WHEN** the hub loads its config
- **THEN** the stall interval is `72h`, `1h`, `48h`, `0`, `0`, `-1h`
  (off) and `72h` respectively

#### Scenario: An off or unparsable stall says so

- **GIVEN** `outcome_stall = "0"` or `outcome_stall = "bogus"`
- **WHEN** the hub loads its config
- **THEN** a warning rides the hub snapshot's `ConfigWarnings`: an
  unparsable value falls back to `72h`, and `0` means outcome waits
  open no stall case

### Requirement: The wait survives the API boundary

`epic-outcome-FR-006`

The outcome and the wait MUST ride the snapshot additively: the plan's
outcome and the epic's pieces-done, wait and wait-since fields cross
the API, so clients and hubs of any vintage work together — newer
fields are ignored by older clients and omitted by older hubs. An
absent outcome MUST decode to `merged` at the reader, never to an
invented value; a nil wait MUST stay nil across the wire; an empty
outcome MUST stay empty. Wrap-up epics MUST behave as they always
did: no outcome-specific code touches their path, and the wait reads
the same watcher their piece closes on.

#### Scenario: A round-trip with outcome and wait

- **GIVEN** a plan with outcome `released` and an epic with its
  pieces-done stamp, wait and wait-since set
- **WHEN** they cross to a client and back
- **THEN** every field survives unchanged

#### Scenario: Nil waits stay nil

- **GIVEN** an epic with no pieces-done stamp, no wait and no
  wait-since
- **WHEN** it crosses to a client and back
- **THEN** the fields stay nil on both sides of the wire; an older
  hub's omission yields the same empty wait, and a plan it omits
  yields an outcome that reads as `merged`

#### Scenario: Wrap-up epics are untouched

- **GIVEN** a wrap-up epic whose release piece closes on its release
- **WHEN** the outcome feature is in the hub
- **THEN** it behaves as before: its piece closes the same way, and
  the wait reads the same watcher it closes on

## MODIFIED Requirements

None — `openspec/specs/` is empty; every requirement here is new to
the `epic-outcome` capability.

## REMOVED Requirements

None.
