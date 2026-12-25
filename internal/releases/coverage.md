# Coverage strategy: cutting a release (#549) and saying when one is due (#550)

This is the coverage-strategy artifact PR #553 owes Constitution IV for
its two slices — #549, "cut a release from the Releases pane", and #550,
"say when a release is due": the layers,
targets, and gates its tests answer to, and the branch inventory that
says what the suite does not pin yet. It was written after the fact
because the slices landed without a spec or plan artifact (the review's
CRITICAL finding), so it doubles as the record of that debt: every
not-yet-pinned branch below is either filed as follow-up from the review
or accepted with its reason.

## Strategy by layer: cutting (#549)

| Layer | Tests | Target |
|---|---|---|
| `internal/releases` — plan/cut core | `TestNewPlan_ReadyRelease`, `TestNewPlan_FailedChecks`, `TestNewPlan_FirstRelease`, `TestNewPlan_Errors`, `TestParseCommit`, `TestNextTag`, `TestCut_Dispatches`, `TestCut_NoRunShowsUp`, `TestCut_Refuses`, `TestCut_DispatchFails`, `TestCut_RunLookupErrors`, `TestCut_SkipsOtherRuns`, `TestCICheck_ReadsEveryPage`, `TestRunStateActive`, `TestReleaseBranch`, `TestCallsShipWithTag` (cut_test.go, releases_test.go — pinning plan.go, gate.go, workflow.go, run.go); releasing the newest green commit as ship v0.14.0's `gh ship release` does: `TestCICheck_CIChecks`, `TestCICheck_WithoutCIChecks`, `TestReleaseWorkflow_ReadsCIChecksAndPin`, `TestNewPlan_GreenHeadWithOtherChecksGoing`, `TestNewPlan_WalksBackToGreen`, `TestNewPlan_WalkStops`, `TestNewPlan_OldPinRefusesAnOlderCommit`, `TestCut_OlderCommitFromAReleaseBranch`, `TestCut_HeadOnTheBranch`, `TestCut_HeadMovedSinceThePlan`, `TestCut_ReleaseBranchLeftOver`, `TestCut_ReleaseBranchCleanup`, `TestCut_TakesATagUpToTheRefLimit`, `TestCut_RefusesATagPastTheRefLimit`, `TestCut_OldPinRefusesAnOlderCommit` (walk_test.go); `TestForceRefAndDelete` (internal/gh) | Every `NewPlan` GitHub read's failure branch is pinned — a hard error (`errs[path]`) and the tolerated 404s (`TestNewPlan_Errors`) — plus every check-failure path and the full cut/refusal/dispatch/poll cycle, and the release branch kept inside GitHub's ref-name limit with both boundaries pinned. No test touches the network: the `fakeAPI`/`fakeGitHub` seams answer every REST path and POST. |
| `internal/api` — wire + refusal | `TestCutRelease_RunsOnlyAsTheVouchedOwner`, `TestCutRelease_OverTheSocket`, `TestReleaseErrorsMapToCodes` (release_test.go), `TestEveryProcedureIsDecidedForTheAgent` (agent_test.go) | The converters round-trip over a real socket, CutRelease is owner-only, and the agent token is decided for every procedure — ReleasePlan allowed, CutRelease refused at both the LAN listener and the handler. |
| `internal/hub` — hub methods | `TestCutRelease_Dispatches`, `TestCutRelease_Refuses`, `TestCutRelease_OneAtATime` (hub/release_test.go) | The hub re-plans before cutting, refuses what the plan refuses, and holds one cut per repo; `hubtest/fake.go` carries the ReleasePlan/CutRelease fields. |
| `cmd/gh-hud` — CLI | `TestCutRelease_AsksThenCuts`, `TestCutRelease_DoesntCut`, `TestCutRelease_YesAndErrors`, `TestCutRelease_RunNotRead`, `TestCutRelease_OlderCommit`, `TestCutRelease_TimedOut`, `TestRunReleaseUsage` (release_test.go) | The subcommand asks before cutting, honors `--yes`, and exits 1 on refusal and agent-token errors. |
| macOS sheet | GHHudChecks `// MARK: cut release (#549)` block (CutReleaseSheet/CutPlan/Releases) | The sheet groups the plan's commits, disables Release unless every check passes, accepts only the planned-or-rechecked tag, and summarizes a first release. |

## Strategy by layer: when a release is due (#550)

| Layer | Tests | Target |
|---|---|---|
| `internal/releases` — due rules (due.go, releases.go) | `TestRepoDue_Rules`, `TestParseAge`, `TestParseManifest_ReleaseRules`, `TestNextTagFor`, `TestWatcher_TalliesUnreleasedCommits` (due_test.go) | Each threshold, `off` and the defaults decide as documented; the manifest's rules parse, and a bad block falls back with an error; the watcher tallies commits by kind from the compare it already reads. |
| `internal/dispatch` — case, answer, snoozes (release_due.go) | `TestReleaseDueCase_OpensAndCloses`, `TestReleaseDueCase_Holds`, `TestSnoozeRelease`, `TestReleaseSnoozes_Unreadable`, `TestReleaseAnswer_Decision`, `TestCaseAction_ReleaseValidates`, `TestRunReleaseCase` (release_due_test.go) | A case opens per due repo, holds while a run, an epic or a snooze does, and closes on a release. Snoozes persist and expire, and an unreadable file is logged. The supervisor's answer is validated, and the hub never executes a release action. |
| `internal/hub` — snooze and alert | `TestSnoozeRelease_Days` (release_test.go), `TestReleaseDueAlertsOncePerAnswer`, `TestReleaseDueQuietWithAlertsOff` (alerts_test.go) | Days map to a duration and out-of-range ones are refused; one alert per answer, none with alerts off. |
| `internal/api` — wire | `TestSnoozeRelease_OverTheSocket`, `TestCaseAction_ReleaseRoundTrips` (release_test.go), `TestEveryProcedureIsDecidedForTheAgent` (agent_test.go) | The RPC and the release action survive the wire; the agent token may snooze. |
| Clients | GHHudChecks `// MARK: release due (#550)` block; Android `CaseRowActionsTest` | The case row's title, status and release tag; Android leaves the release action out and keeps the other actions' indexes. |

## Gates

- `make ci` — tidy, proto-check, lint, `go test -race -shuffle=on ./...`, vuln. The Go layers above run under `-race` and shuffle order; a regression in any pinned branch fails this gate.
- `make mac-check` — `swift run GHHudChecks` from `macos/`. The sheet's checks run here.
- GitHub CI additionally runs the ubuntu leg of `go test`; a macOS leg GitHub cancels before a runner takes it doesn't block the cut — `ciruns.UnacquiredMacOS` (internal/ciruns) encodes the same call for the CI check, and `TestNewPlan_FailedChecks` pins both its tolerated and refused readings.

## Traceability (#549 scope → tests)

- Plan preview: latest semver tag, default branch + HEAD, unreleased
  commits by type, suggested tag → `TestNewPlan_ReadyRelease`,
  `TestNewPlan_FirstRelease`, `TestNextTag`, `TestParseCommit`.
- Workflow found the way `gh ship` finds it → `TestCallsShipWithTag`,
  `TestNewPlan_ReadyRelease` (ci.yml skipped, release.yml found).
- Each check with its result, macOS-cancelled exception →
  `TestNewPlan_FailedChecks`, `TestNewPlan_Errors` (tolerated 404s),
  `TestCICheck_ReadsEveryPage`.
- Cut re-plans and refuses on any failed check or moved HEAD →
  `TestCut_Refuses`, `TestCutRelease_Refuses`.
- A tag whose release branch would pass GitHub's 255-byte ref-name limit
  refuses the cut before any branch-creating call (#812), both boundaries
  pinned → `TestReleaseBranch`, `TestCut_TakesATagUpToTheRefLimit`,
  `TestCut_RefusesATagPastTheRefLimit`.
- Cut dispatches and finds the run → `TestCut_Dispatches`,
  `TestCut_NoRunShowsUp`, `TestCut_DispatchFails`,
  `TestCut_RunLookupErrors`, `TestCut_SkipsOtherRuns`.
- One cut per repo, owner-only, agent token denied, snapshot repos only →
  `TestCutRelease_OneAtATime`, `TestCutRelease_RunsOnlyAsTheVouchedOwner`,
  `TestEveryProcedureIsDecidedForTheAgent`.
- CLI asks then cuts, `--yes`, exit codes → `TestCutRelease_AsksThenCuts`,
  `TestCutRelease_DoesntCut`, `TestCutRelease_YesAndErrors`,
  `TestCutRelease_TimedOut`.
- Mac sheet gating → GHHudChecks cut-release block.

## Traceability (#550 scope → tests)

- Commit types and oldest commit from the compare →
  `TestWatcher_TalliesUnreleasedCommits`.
- `repos.yaml` rules, per-repo settings, `off` and defaults →
  `TestParseManifest_ReleaseRules`, `TestParseAge`, `TestRepoDue_Rules`.
- Case lifecycle and its holds → `TestReleaseDueCase_OpensAndCloses`,
  `TestReleaseDueCase_Holds`, `TestSnoozeRelease`.
- The supervisor's answer, and `release` as an action the hub refuses to
  run → `TestReleaseAnswer_Decision`, `TestRunReleaseCase`,
  `TestCaseAction_ReleaseValidates`.
- Snooze by day, week or next release, saved in the state dir →
  `TestSnoozeRelease`, `TestSnoozeRelease_Days`,
  `TestSnoozeRelease_OverTheSocket`, `TestReleaseSnoozes_Unreadable`.
- Alert when the answer lands → `TestReleaseDueAlertsOncePerAnswer`.
- The case row → GHHudChecks release-due block.

## Not yet pinned (filed from the PR #553 review)

Cover-or-accept inventory. Each row names the branch the suite would not
catch today. All are filed as follow-up issues from the review rather
than changed in that PR, except where a row says it's accepted:

- `ReleasePlanToPB`/`FromPB`, `CutResultToPB`/`FromPB` direct round-trips
  (clamp32, nil-vs-empty, Ready recomputation).
- Hub: parallel cuts across repos, reuse after completion, mid-cut caller
  cancellation (`WithoutCancel`), fromConnect error
  mapping, unguarded `<-gh.posting`/`<-done` receives.
- `findRun`: ctx.Done.
- `ciruns.UnacquiredMacOS` remaining branches: steps-non-empty with empty
  runner_name.
- `printPlan` display branches and ErrRefused/ErrAgentRelease stderr
  assertions; `-json` on `gh-hud release` (Constitution III).
- `NextTag`/`readCommits` boundaries: the 250-commit truncation, the
  no-latest-tag Ahead cap at one page.
- Per-identifier GoDoc on the check constants (DR-001), gaze baselines
  for the new code.
- macOS wiring (#618): `HubConnection.snoozeRelease`/`releasePlan`/
  `cutRelease` requests, the Snooze menu's days (1, 7, 0), the case's
  **Cut Release…** button building its `CutTarget`, and
  `CutReleaseSheet`'s call to `cutRelease`.
- `hub.publish()` routing `ReleaseDue` alerts only on the hub that owns
  dispatch (#622).
- `buildHub`'s `disp.SetReleases` call. Accepted: it's one line of wiring
  in `main`, and without it no release_due case ever opens.
