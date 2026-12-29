# Design

## Context

See proposal.md — Why. An epic's plan already carries nodes, phases,
after-edges, gates, areas, rules, and the `release_wrapup` path closes
its piece when the release is out. None of that changes. What was
missing was an outcome: how far past the merges the epic should stay
open, what it waits on, and when that wait is worth escalating. The
hub already fetches the releases snapshot (for `release_due`) and the
toolkit coordinator snapshot; a wait should read those, not burn
GitHub budget. Cutting a release must stay with the owner — the hub
never cuts one.

## Goals / Non-Goals

**Goals:**

- An epic names `merged | released | rolled-out`; a finished epic
  whose outcome doesn't hold stays open and says what it waits on in
  both the status comment and the snapshot.
- The two waits cost no GitHub budget and never mistake "can't
  check" for "done".
- A configurable stall threshold opens an `epic_stall` case that
  proposes the escalation (and, for a release wait, the `Cut Release`
  action) without ever cutting on the hub.
- Wire the rollout leg through the toolkit's in-memory snapshot with
  the same reachability as its watcher — a toolkit that starts late is
  seen from its first check.

**Non-Goals:**

- Changing how wrap-up epics close their release piece
  (`release_wrapup.go`).
- A hub-side `CutRelease` from a stall case — `ExecuteCaseAction`
  still refuses every `CaseActionRelease`.
- Per-epic/per-stage stall knobs; one hub-wide `outcome_stall` is the
  control.
- A new external dependency or store for rollouts; the toolkit is the
  source or the wait stays unknown.

## Decisions

- **D-01: Outcome lives on the plan, defaulting to `merged`.** Type
  `epic.Outcome` with free functions `Defaulted`/`Valid`, field
  `Plan.Outcome`. An absent outcome means `merged`; `Answer.Outcome`
  is trimmed, length-checked (64 characters, refused without echoing
  the value — a planner's answer is data) and validated in
  `BuildPlan`. Free functions, not methods: `Outcome` is a bare value
  with no fields to share, and the package's helpers (`ParseRef`,
  `Short`, `Refresh`) already set that style; it also keeps the
  package's cohesion metric from reading value-type helpers as
  disconnected methods.
  - Alternative: a separate epic-level flag. Rejected — the outcome
    is part of what the owner approves, not a side knob; it must be
    in `Plan`.

- **D-02: Outcome is part of the plan ID when it isn't `merged`.**
  `planID` prefixes `outcome <value>\n` for non-merged plans; a
  `merged` plan's ID stays what it always was. This re-asks for
  approval when the owner widens the outcome, but never for work
  already tracked.
  - Alternative: always include outcome in the ID. Rejected — it
    would force a re-approval of every existing `merged` plan on
    upgrade.

- **D-03: Pieces-done anchoring, with the wait as one cohesive unit
  on the epic.** `Epic.PiecesDone` is stamped once when every piece
  first becomes `done`/`dropped`; `WaitingSince` is stamped when the
  wait is first seen. The whole finish bookkeeping — reset, stamp,
  note — lives in `Epic` (`ResetFinish`, `StampPiecesDone`,
  `NoteOutcomeWait`) so the episode semantics are decided in one
  place: a wait that moves (release → rollout) keeps its clock, and
  only a wait that clears and returns starts a new one. The stamp is
  persisted with the dispatch state; if it is lost (a restart without
  state), the next check re-stamps the pieces at that moment and the
  wait is measured against the new stamp — fail-closed: a lost state
  re-anchors forward and never closes an epic. `Complete`/`Summary`
  are set only when the outcome holds; while waiting, `Complete`
  stays nil.
  - Alternative: release must simply exist. Rejected — a release that
    predates the pieces does not prove they shipped.

- **D-04: What can't be checked waits, saying so.** `outcomeWait` on
  a finished epic, under `d.mu`: `merged` always holds; `released`
  needs the releases snapshot; `rolled-out` needs the rollout source.
  Each failure mode returns a distinct `WaitsOn` string (the watcher
  isn't watching the repo, `latest vX.Y.Z predates the pieces`, the
  toolkit is off, the rollout stage names, `no rollout of it has
  run`, `isn't in the toolkit's manifest`). A toolkit that isn't
  running is an error path like any other: never done, never a panic,
  named in the wait. Both snapshot reads (`relSrc`, `rollSrc`) are
  non-blocking in-memory reads taken under `d.mu` — no lock is
  acquired inside them, so the check can't deadlock against the
  refresh loop.
  - Alternative: treat unknown as done to auto-close. Rejected — the
    requirement is to never mistake unknown for done (the owner
    checks by hand otherwise).

- **D-05: A dedicated stall case, not a flag on the epic.** New
  `CaseEpicStall` with `epicStallCase{Ref,Repo,Num,WaitsOn,Kind,Next,
  Since}`, keyed `epic_stall|owner/repo|epic #N`, stamped
  `WaitsOn|SinceRFC3339|Next`. `epicStallCasesLocked` reads
  `d.epics` under `d.mu` past `OutcomeStallEvery()`;
  `fileEpicStallProposalsLocked` files one `ProposalApplied` by
  gh-hud (like `release_due`'s answer) with `DecideEscalate` and
  `stallSummary` (`finished pieces have waited …`), plus a
  `CaseActionRelease` when kind is `release` and `Next` is non-empty
  via `releases.NextTagFor`. `supStatesLocked`/`superviseRuns` treat
  it as its own answer and never give it to the supervisor. The train
  rebuild (`train.epicstall`, `updateTrain`, `openCases`) drops it
  when the wait clears; a moved wait changes the stamp and re-files.
  - Alternative: a label or alert alone. Rejected — a case is visible
    in the plan, survives restarts, carries the `Cut Release` action,
    and already has the escalation/proposal lifecycle.

- **D-06: One knob: `[epics] outcome_stall`, with visible fallbacks.**
  `EpicsConfig.OutcomeStall` (TOML `outcome_stall`),
  `OutcomeStallEvery()` returning `72h` for `""` or unparsable (same
  fallback the fleet's poll uses), `0`/below meaning off. Both edges
  warn at load and surface in the status views: an unparsable value
  falls back to `72h` with a warning naming it, and a value that
  turns the stall off warns that outcome waits open no stall case —
  silence would hide a config mistake behind missing cases. The
  checker is one function beside its neighbors; it nudges the config
  package's cohesion metric by one component, below the gate's
  threshold.
  - Alternative: per-repo config. Rejected — the issue tracks one
    fleet-wide wait; per-repo knobs add surface for no signal.

- **D-07: Rollouts from the toolkit, via a narrow interface.**
  `RolloutSource{RolloutDone(repo,tag)(bool,string)}` on
  `Dispatcher`, set with `SetRollouts`. Production adapter
  `toolkitRollouts{now func()*toolkit.Coordinator}` reads
  `Snapshot()` for the tool whose `Release == repo` and the rollout
  of that tool's version (bare, `v`-trimmed) matching the release
  tag; stages done/failed/cancelled/proposed/in-progress. Wired in
  `buildHub` as `toolkitRollouts{now: toolkitNow}` so a late-starting
  toolkit is seen from its first check. Nil source means "unknown —
  still waiting".
  - Alternative: GitHub check-runs or a new watcher. Rejected — the
    toolkit already knows; duplicating it burns budget and a second
    watcher would lag.

- **D-08: Snapshot + wire, verbatim.** Proto `Epic.pieces_done=28`,
  `waits_on=29`, `waiting_since=30`, `EpicPlan.outcome=10` (additive;
  older peers ignore them, older hubs omit them and the receiver
  defaults to `merged`/empty wait). Mapped in `internal/api/convert.go`
  (`epicPlanToPB`/`FromPB`, `epicToPB`/`FromPB` with
  `ts`/`tsPtr`/`fromTS`/`fromTSPtr`); nil waits stay nil across the
  round-trip and are pinned by a test at the convert layer.
  Go/Swift/Kotlin clients regenerated via `make proto`. The status
  comment (`renderStatus`) shows `**Waiting on …** — since …` with
  the wait escaped (`waitMarkdown` — markdown-active characters in an
  identifier render as text, never as formatting); the Plan tab
  (`epicStatus`) shows `pieces done · waiting on … for … · counts`.
  README § Outcomes documents it, including each uncheckable wait's
  remediation.

- **D-09: Planner prompt.** `epicBrief` gains the `outcome` paragraph
  listing `merged|released|rolled-out` with the "say
  released/rolled-out only when the text says the work isn't done at
  the merge — a rollout, a ship, an announce" heuristic, example JSON
  carries `"outcome":"merged"`, `prevSection` carries the prior
  plan's `Outcome`. No new planner binary; the instruction is the
  contract.

- **D-10: Tests pin the contract, not the clock.** The wait lines are
  asserted exactly (comment, Plan tab, stall summary, every rollout
  stage); the episode and re-anchoring semantics are pinned against
  injected clocks; the nil-round-trip seam is covered at
  `internal/api`. Fixtures reuse what exists: `fakeRelSrc`
  (`release_due_test.go`) backs the release leg, and the stall tests
  carry their own release and rollout fakes. Synchronize with fakes
  and channels, never sleeps; the dispatcher tests run under `-race`.

## Risks / Trade-offs

- **Release clock skew.** `PiecesDone` is `time.Now()` on the hub
  that saw the finish; `ReleasedAt` is GitHub's publish time. If
  clocks drift, a release moments after the pieces could appear to
  predate them and keep waiting until the next release. → Mitigation:
  wait stays open — never auto-closes — and the owner sees `latest
  vX.Y.Z predates the pieces`; the next release clears it. No silent
  loss.

- **Rollout tag matching is bare-version.** Comparing
  `strings.TrimPrefix(tag,"v")` on both sides matches ship's
  `v1.2.3` to toolkit `1.2.3`. A tool that tags without `v` or with
  build metadata could mismatch. → Mitigation: the mismatch leaves
  the wait as "still waiting" with a reason (`no rollout …` / `isn't
  in manifest`), escalating to `epic_stall` instead of closing
  early.

- **Stall summary is whole-days.** `stallSummary` reports
  `int(hours/24)` days to avoid churn; a wait of 25h and 47h both
  read `1d`. The stamp still includes `WaitingSince` RFC3339, so the
  case does not churn from the summary alone and re-stamps only on a
  moved wait. The case's decision is not re-written every hour.

- **Ancient plans without outcome.** Old plans stored before the
  feature have `Plan.Outcome == ""` → `Defaulted` reads `merged`.
  They finish as before and never wait, so upgrades don't surprise
  owners with new waits.

## Migration Plan

- Deploy the hub; older snapshots have no wait fields, new code
  defaults them. Existing `merged` plans' IDs are unchanged, so no
  re-approval.
- Owners opt into `released`/`rolled-out` by editing the epic's text
  to name it; the next read proposes a plan with the new outcome,
  asking for approval.
- To turn off escalation, set `outcome_stall = "0"` in the hub's TOML
  (a load warning says cases are off); to tighten it, set `"24h"` etc.
  Unset stays `72h`.
- Rollback: revert the hub; proto fields 28–30/10 are ignored by
  older code, old plans lack them and default to `merged`. The dispatch
  state file is the one thing that doesn't roll back: a waiting epic
  keeps its `pieces_done`/`waits_on`/`waiting_since` there, an older
  hub ignores the keys, sees the pieces done and offers `gh-hud epic
  finish` over a live wait — finish the waiting epics, or accept
  closing them early, before reverting.

## Open Questions

None — the issue's clarification markers were all resolved by
the implemented defaults (72h stall, watcher/toolkit snapshots as
sources, wait text as `WaitsOn`, hub-refused release cut).
