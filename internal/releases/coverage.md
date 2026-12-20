# Coverage strategy: cutting a release (#549)

This is the coverage-strategy artifact the #549 slice — "cut a release
from the Releases pane", PR #553 — owes Constitution IV: the layers,
targets, and gates its tests answer to, and the branch inventory that
says what the suite does not pin yet. It was written after the fact
because the slice landed without a spec or plan artifact (the review's
CRITICAL finding), so it doubles as the record of that debt: every
not-yet-pinned branch below is filed as follow-up from the review.

## Strategy by layer

| Layer | Tests | Target |
|---|---|---|
| `internal/releases` — plan/cut core | `TestNewPlan_ReadyRelease`, `TestNewPlan_FailedChecks`, `TestNewPlan_FirstRelease`, `TestNewPlan_Errors`, `TestParseCommit`, `TestNextTag`, `TestCut_Dispatches`, `TestCut_NoRunShowsUp`, `TestCut_Refuses`, `TestCut_DispatchFails`, `TestCallsShipWithTag` (cut_test.go, releases_test.go — pinning plan.go, gate.go, workflow.go, run.go) | Every `NewPlan` GitHub read's failure branch is pinned — a hard error (`errs[path]`) and the tolerated 404s (`TestNewPlan_Errors`) — plus every check-failure path and the full cut/refusal/dispatch/poll cycle. No test touches the network: the `fakeAPI`/`fakeGitHub` seams answer every REST path and POST. |
| `internal/api` — wire + refusal | `TestCutRelease_RunsOnlyAsTheVouchedOwner`, `TestCutRelease_OverTheSocket`, `TestReleaseErrorsMapToCodes` (release_test.go), `TestEveryProcedureIsDecidedForTheAgent` (agent_test.go) | The converters round-trip over a real socket, CutRelease is owner-only, and the agent token is decided for every procedure — ReleasePlan allowed, CutRelease refused at both the LAN listener and the handler. |
| `internal/hub` — hub methods | `TestCutRelease_Dispatches`, `TestCutRelease_Refuses`, `TestCutRelease_OneAtATime` (hub/release_test.go) | The hub re-plans before cutting, refuses what the plan refuses, and holds one cut per repo; `hubtest/fake.go` carries the ReleasePlan/CutRelease fields. |
| `cmd/gh-hud` — CLI | `TestCutRelease_AsksThenCuts`, `TestCutRelease_DoesntCut`, `TestCutRelease_YesAndErrors`, `TestRunReleaseUsage` (release_test.go) | The subcommand asks before cutting, honors `--yes`, and exits 1 on refusal and agent-token errors. |
| macOS sheet | GHHudChecks `// MARK: cut release (#549)` block (CutReleaseSheet/CutPlan/Releases) | The sheet groups the plan's commits, disables Release unless every check passes, accepts only the planned-or-rechecked tag, and summarizes a first release. |

## Gates

- `make ci` — tidy, proto-check, lint, `go test -race -shuffle=on ./...`, vuln. The Go layers above run under `-race` and shuffle order; a regression in any pinned branch fails this gate.
- `make mac-check` — `swift run GHHudChecks` from `macos/`. The sheet's checks run here.
- GitHub CI additionally runs the ubuntu leg of `go test`; a macOS leg GitHub cancels before a runner takes it doesn't block the cut — `unacquiredMacOS` (gate.go) encodes the same call for the CI check, and `TestNewPlan_FailedChecks` pins both its tolerated and refused readings.

## Traceability (#549 scope → tests)

- Plan preview: latest semver tag, default branch + HEAD, unreleased
  commits by type, suggested tag → `TestNewPlan_ReadyRelease`,
  `TestNewPlan_FirstRelease`, `TestNextTag`, `TestParseCommit`.
- Workflow found the way `gh ship` finds it → `TestCallsShipWithTag`,
  `TestNewPlan_ReadyRelease` (ci.yml skipped, release.yml found).
- Each check with its result, macOS-cancelled exception →
  `TestNewPlan_FailedChecks`, `TestNewPlan_Errors` (tolerated 404s).
- Cut re-plans and refuses on any failed check or moved HEAD →
  `TestCut_Refuses`, `TestCutRelease_Refuses`.
- Cut dispatches and finds the run → `TestCut_Dispatches`,
  `TestCut_NoRunShowsUp`, `TestCut_DispatchFails`.
- One cut per repo, owner-only, agent token denied, snapshot repos only →
  `TestCutRelease_OneAtATime`, `TestCutRelease_RunsOnlyAsTheVouchedOwner`,
  `TestEveryProcedureIsDecidedForTheAgent`.
- CLI asks then cuts, `--yes`, exit codes → `TestCutRelease_AsksThenCuts`,
  `TestCutRelease_DoesntCut`, `TestCutRelease_YesAndErrors`.
- Mac sheet gating → GHHudChecks cut-release block.

## Not yet pinned (filed from the PR #553 review)

Cover-or-accept inventory. Each row names the branch the suite would not
catch today; all are filed as follow-up issues from the review rather
than changed in that PR:

- `ReleasePlanToPB`/`FromPB`, `CutResultToPB`/`FromPB` direct round-trips
  (clamp32, nil-vs-empty, Ready recomputation).
- Hub: parallel cuts across repos, reuse after completion, mid-cut caller
  cancellation (`WithoutCancel`), deadline propagation, fromConnect error
  mapping, unguarded `<-gh.posting`/`<-done` receives.
- `findRun`: filter pinning (head SHA, since), ctx.Done /
  REST-error-then-success interleave, and the swallowed REST errors
  (CS-006: document where ignored).
- `unacquiredMacOS` remaining branches: steps-non-empty with empty
  runner_name; `ciCheck` pagination past page one (gate fails open).
- `printPlan` display branches and ErrRefused/ErrAgentRelease stderr
  assertions; `-json` on `gh-hud release` (Constitution III).
- `NextTag`/`readCommits` boundaries: the 250-commit truncation, the
  no-latest-tag Ahead cap at one page.
- Package-level `activeRun` mutability (go CS-007), per-identifier GoDoc
  on the check constants (DR-001), gaze baselines for the new code.
