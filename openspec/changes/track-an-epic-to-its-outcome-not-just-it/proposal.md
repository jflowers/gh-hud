# Proposal: track-an-epic-to-its-outcome-not-just-it

## Why

An epic is finished when its pieces close (issue #1036: "The owner
still checks by hand that the work was released, rolled out and
works"). Today an epic closes at its last merge; the owner must then
check by hand that the work actually shipped. The hub should keep the
epic open until the outcome the epic names holds — released or rolled
out — and say what it waits on, escalating only when the wait stalls.

## What Changes

- **An epic states its outcome** — `merged` (the default, ending at
  the merges), `released` (a release of the repo published after the
  pieces), or `rolled-out` (that release's rollout done too). The
  planner reads it from the epic's text; an absent outcome means
  `merged`, so old plans behave as they always did. The outcome is
  part of the plan's identity when it isn't `merged`, so changing it
  asks for approval again; a `merged` plan's ID stays what it always
  was.
- **A finished epic whose outcome doesn't hold yet stays open.** The
  hub records the moment the pieces finished, works out what the
  outcome still waits on, and — while it waits — leaves the epic
  unfinished, carrying the wait and its start on the epic. The finish
  summary is drafted only when the outcome holds.
- **The wait costs no GitHub budget and never mistakes unknown for
  done.** `released` holds when the repo's latest release — from the
  releases watcher — postdates the pieces; `rolled-out` when the
  toolkit's rollout of that release is done. What can't be checked —
  the repo isn't watched, the toolkit is off — keeps waiting, saying
  so.
- **What the epic waits on is visible.** The epic status comment
  gains a **Waiting on …** line and the Plan tab shows `pieces done ·
  waiting on … for 48h · counts`; identifiers in the wait render
  verbatim, never as formatting. The wait rides the snapshot on
  additive proto fields, and the Go/Swift/Kotlin clients are
  regenerated.
- **A stalled wait opens a case.** Past `[epics] outcome_stall`
  (duration string, default `72h`; `0` turns it off, unparsable falls
  back to `72h`) a finished, waiting epic becomes an `epic_stall`
  case, stamped with the wait and its start. gh-hud answers it itself
  — applied from the start, never the supervisor's — with the wait
  summary and, when it waits on a release, the `Cut Release …` action
  for the tag the releases watcher names next. The case clears when
  the wait does; a moved wait re-stamps and re-files.
- **Cutting the release stays with the owner.** The hub still refuses
  every release action from a case; the proposal's action opens the
  release sheet on the client, never on the hub.
- **Wrap-up epics behave as they do today.** The wrap-up path is
  unchanged; the outcome wait reads the same watcher their piece
  closes on.
- **Config and wiring.** `outcome_stall` joins `[epics]` with a load
  warning when it can't be parsed or turns the case off; the rollout
  wait is wired to the toolkit's snapshot, so a toolkit that starts
  late is seen from its first check; the train surfaces `epic_stall`
  cases and their answers.
- **Planner prompt** gains the `outcome` paragraph and its example
  carries `"outcome": "merged"`.

Out of scope:

- Changing how wrap-up epics close their release piece or how they
  are opened.
- Any new hub action that cuts a release; every release action stays
  hub-refused.
- A general stall knob per epic or per stage — one hub-wide
  `outcome_stall` is the control.

## Capabilities

### New Capabilities

- `epic-outcome`: how far an epic tracks work past the merges —
  outcome on the plan, waiting on a release or rollout with
  pieces-done anchoring, visible wait, stall escalation, and
  owner-retained release cut.

### Modified Capabilities

None — `openspec/specs/` is empty (`specs/.gitkeep`); every
requirement here is new to `epic-outcome`.

## Constitution Alignment

- **I. The Owner Decides.** The outcome is part of the plan you
  approve — widening it asks again — and cutting a release from a
  stall case stays refused on the hub: the action opens the release
  sheet, the owner cuts. The stall case escalates; it never acts.
- **II. Never Lose Work.** A wait never auto-closes and never drops
  the epic: unknown is not done, a lost pieces-done stamp re-anchors
  forward, and the epic stays open, listed and checked until its
  outcome holds.
- **III. Fail Closed, and Say Why.** Every uncheckable wait names
  itself — the releases watcher isn't watching the repo, the toolkit
  is off — and a stall value that can't be parsed or turns the case
  off says so at load, visibly.
- **IV. One Hub, Many Clients.** The wait is decided in the hub and
  rides the snapshot additively: older clients ignore the fields,
  older hubs' omissions decode to today's behavior, and the TUI and
  apps only read it.
- **V. Least Access.** The wait reads snapshots a refresh already
  fetched — no new GitHub queries, no new credentials, no new store.
- **VI. Tests Prove Behavior.** Every scenario in the delta has a
  test that fails when the behavior is removed: the wait lines are
  asserted exactly, the episode and re-anchoring semantics are
  pinned, and the nil-round-trip seam is covered at the convert
  layer.

## Impact

- Code: `internal/epic/epic.go` (Outcome, Plan.Outcome,
  Epic.PiecesDone/WaitsOn/WaitingSince, Answer.Outcome, BuildPlan
  validation, planID), `internal/dispatch/epics.go`
  (noteFinishedLocked, outcomeWait, latestReleaseLocked, planID,
  epicBrief/prompt, prevSection), `internal/dispatch/epic_stall.go`
  (new: CaseEpicStall, RolloutSource, SetRollouts,
  epicStallCasesLocked, fileEpicStallProposalsLocked),
  `internal/dispatch/supervisor.go` + `supervisor_run.go`
  (answer/proposal handling for epic_stall, skip supervisor),
  `internal/dispatch/train.go` (train.epicstall, updateTrain,
  openCases), `internal/dispatch/dispatch.go` (relSrc/rollSrc),
  `internal/config/config.go` + `internal/config/epics_test.go`
  (OutcomeStall, OutcomeStallEvery), `internal/dispatch/epic_status.go`
  (waiting line), `internal/ui/plan.go` (Plan-tab wait),
  `cmd/gh-hud/main.go` + `cmd/gh-hud/toolkit.go` (toolkitRollouts,
  wiring), `proto/ghhud/v1/hub.proto` + `internal/api/convert.go` +
  generated Go/Swift/Kotlin clients.
- APIs: proto `Epic` fields 28–30 and `EpicPlan` field 10 are
  additive; older clients ignore them, older hubs omit them
  (defaulting to `merged`).
- Dependencies: none new; reuses the existing releases watcher and
  toolkit coordinator snapshots.
- Docs: `README.md` § Outcomes, `CHANGELOG.md` [Unreleased] entry.
