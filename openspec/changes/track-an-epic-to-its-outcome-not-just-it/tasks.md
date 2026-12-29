# Tasks

## How to work

- These checkboxes are the implement step's contract. Each flips only
  when its task is done and its verification passes — never in
  advance, and not in this review round.
- Write the test first: each behavior lands with a test that fails
  without it, asserting the exact string, ref or state. A test that
  still passes when its line is deleted proves nothing.
- Contract coverage is the bar: every P0 effect this change adds —
  each return, each error, each posted line — is asserted by name.
  The line-coverage floor in `ci.yml` is the floor, not the goal.
- Unit tests live beside the code they cover. The dispatcher's
  integration tests drive a fresh Dispatcher with fakes — the
  releases fake from `release_due_test.go`, the rollout fake from
  `epic_stall_test.go` — and synchronize with channels, never sleeps.
- The bar before any box flips: `go test -race -shuffle=on ./...`
  green, Gaze's gate clean (a function this change adds or worsens
  stays under the CRAP thresholds in `.gaze.yaml`), and the coverage
  floor in `ci.yml` holds.

## 1. Epic model and plan outcome

- [x] 1.1 Add the `Outcome` type, the constants
  `OutcomeMerged|OutcomeReleased|OutcomeRolledOut`, the free
  functions `Defaulted` and `Valid`, `Plan.Outcome` and
  `Epic.PiecesDone/WaitsOn/WaitingSince` to `internal/epic/epic.go` —
  verify `go test ./internal/epic -run 'TestOutcomeValid|
  TestBuildPlanOutcome' -count=1` passes
- [x] 1.2 Extend `Answer.Outcome` and `BuildPlan` to trim, default to
  `merged`, refuse an unknown outcome with `isn't one of merged,
  released, or rolled-out`, and refuse an oversized one with `the
  outcome is over 64 characters` without echoing it — verify
  `go test ./internal/epic -run 'TestBuildPlanOutcome|
  TestBuildPlanOutcomeTooLong' -count=1` passes
- [x] 1.3 Make `planID` include `outcome <value>` when the defaulted
  outcome isn't `merged`, so a `merged` plan's ID stays stable —
  verify `go test ./internal/dispatch -run TestPlanIDOutcome -count=1`
  passes
- [x] 1.4 Add `EpicsConfig.OutcomeStall` (`outcome_stall` TOML) and
  `OutcomeStallEvery()` with the 72h default, 0-off and
  unparsable→72h fallbacks, each edge warning at load — verify
  `go test ./internal/config -run 'TestOutcomeStallEvery|
  TestOutcomeStallWarn' -count=1` passes

## 2. Finished-but-waiting wait (no GitHub budget, unknown ≠ done)

- [x] 2.1 Stamp the pieces once and keep the wait state on the epic —
  `ResetFinish`, `StampPiecesDone`, `NoteOutcomeWait` — with
  `noteFinishedLocked` delegating to them, keeping `Complete` nil
  while the outcome waits and noting `all %d pieces are finished; it
  now waits on %s (outcome %s)` once — verify
  `go test ./internal/dispatch -run 'TestEpicOutcomeWaitsOnRelease|
  TestEpicOutcomeRolledOut' -count=1` passes
- [x] 2.2 Implement `outcomeWait` and `latestReleaseLocked`:
  `merged` always holds, `released` needs a release published after
  the pieces, `rolled-out` needs the rollout done, and every
  uncheckable case returns an explanatory wait (`the releases watcher
  isn't watching it`, `latest … predates`, `the toolkit is off`, the
  rollout stage names) and never mistakes unknown for done — verify
  `go test ./internal/dispatch -run 'TestEpicOutcome|
  TestOwnTextsNeverNameTool' -count=1` passes
- [x] 2.3 Extend the planner prompt (`epicBrief` + `prevSection`)
  with the `outcome` paragraph and the example carrying
  `"outcome":"merged"` — verify
  `go test ./internal/dispatch -run TestPrevSectionOutcome -count=1`
  passes and the brief's text names the outcome heuristic

## 3. Stalled wait opens an epic_stall case

- [x] 3.1 Create `internal/dispatch/epic_stall.go` with
  `CaseEpicStall`, `RolloutSource`, `SetRollouts`, `epicStallCase`
  (check `epic #N`, stamp `WaitsOn|SinceRFC3339|Next`),
  `epicStallCasesLocked` and `fileEpicStallProposalsLocked`
  (`ProposalApplied` by gh-hud, `DecideEscalate`, `stallSummary`,
  `Cut Release` when kind is `release` and `Next` isn't empty) —
  verify `go test ./internal/dispatch -run 'TestEpicStallCase|
  TestEpicStallProposal' -count=1` passes
- [x] 3.2 Wire the train (`updateTrain`, `openCases`) and the
  supervisor's answer handling so the case is surfaced, answered by
  gh-hud and never given to a supervisor, and carry
  `Dispatcher.relSrc/rollSrc` — verify
  `go test ./internal/dispatch -run 'TestTrain|TestSupervise|
  TestUpdateHeadsOnlyTheHead' -count=1` passes and an `epic_stall`
  case appears in the snapshot when stalled

## 4. Rollout source and hub wiring

- [x] 4.1 Implement `toolkitRollouts.RolloutDone` in
  `cmd/gh-hud/toolkit.go` over the pure `rolloutDoneFrom`, matching
  release tags to toolkit versions bare and naming every stage and
  failure mode — verify `go test ./cmd/gh-hud -run 'TestRolloutDoneFrom|
  TestToolkitRolloutsOffIsNeverDone' -count=1` passes and
  `go vet ./cmd/gh-hud/...` is clean
- [x] 4.2 Wire `disp.SetRollouts(toolkitRollouts{now: toolkitNow})` in
  `buildHub` so a toolkit that starts late is seen from its first
  check — verify, automated under `-race` with a fresh Dispatcher and
  fakes, that a `rolled-out` wait resolves the moment the rollout
  source reports done (`go test -race ./internal/dispatch -run
  TestEpicOutcomeRolledOut -count=1`) and the hub's own wiring tests
  pass (`go test ./cmd/gh-hud -run TestBuildHub -count=1`)

## 5. Snapshot and clients

- [x] 5.1 Add proto fields `Epic.pieces_done=28`, `waits_on=29`,
  `waiting_since=30` and `EpicPlan.outcome=10`, map them in
  `internal/api/convert.go`, regenerate the Go/Swift/Kotlin clients
  with `make proto`, and pin the nil-stays-nil seam — verify
  `go test ./internal/api -run 'TestRoundTrip|TestZeroValuesStayZero'
  -count=1` passes, `make proto` succeeds and
  `go vet ./internal/api/...` is clean
- [x] 5.2 Render the wait in the status comment
  (`internal/dispatch/epic_status.go:renderStatus`, `**Waiting on …**
  — since …`, identifiers escaped verbatim) and the Plan tab
  (`internal/ui/plan.go:epicStatus`, `pieces done · waiting on … for
  … · counts`) — verify `go test ./internal/dispatch -run
  TestRenderStatusWait -count=1` and `go test ./internal/ui -count=1`
  pass

## 6. Docs and release behavior

- [x] 6.1 Document outcomes in `README.md` § Outcomes (the three
  outcomes, the wait's visibility, each uncheckable wait's
  remediation, `outcome_stall` default 72h/0 off, the `epic_stall`
  case) and the `CHANGELOG.md` [Unreleased] entry — verify `README.md`
  contains `Outcomes.`, `outcome_stall`, `epic_stall` and the
  remediation (`toolkit.toml`, `[releases]` manifest)
- [x] 6.2 Verify wrap-up epics still behave as today and every
  release action stays hub-refused — run
  `go test -race ./internal/dispatch -run TestWrapUpRelease -count=1`
  and `go test -race -shuffle=on ./...`; the stall proposal's
  `Cut Release` action carries the hub-refused kind
- [x] 6.3 Keep the clients honest: `make proto-breaking` passes
  against the clients built from main, and `make android` builds —
  `make mac-check` runs on the owner's Mac; CI backstops all three
