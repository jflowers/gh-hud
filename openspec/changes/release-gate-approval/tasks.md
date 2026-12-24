# Tasks

## 1. Finding the run

- [x] 1.1 Detect the `nonce` input, send a random nonce, match `display_title` (internal/releases/run.go, workflow.go) — pinned by TestCut_SendsANonceAndFindsItsRun, TestCut_MakesANonce, TestCut_NoNonceInputSendsNone, TestTitleHasNonce

## 2. Saving cuts

- [x] 2.1 CutStore: atomic write, 7-day drop, bad file reported (internal/releases/cuts.go) — pinned by TestCutStore_DropsWeekOldCuts
- [x] 2.2 Record only the owner's cut (internal/hub/release.go, internal/releases/approve.go) — pinned by TestCutRelease_RecordsOnlyTheOwnersCut, TestGate_RecordRefusesAnyoneButTheOwner, TestCallerOwnerIsTheGatesOwner
- [x] 2.3 Approval survives a restart, and isn't repeated by the next hub — pinned by TestGate_ApprovalSurvivesARestart

## 3. The gate

- [x] 3.1 Approve with a comment naming the plan, guard-aware — pinned by TestGate_ApprovesTheCutsRun, TestGate_GuardedRepoCommentDoesntNameTheTool, TestReviewDeployments
- [x] 3.2 Each rule refusing: unrecorded run, another caller, wrong actor, re-run by someone else, nonce mismatch, no nonce input, tag or commit or workflow mismatch, unexpected environment, none named, token can't approve, tag moved, failed preflight, stale cut, second approval — pinned by TestGate_Refuses
- [x] 3.3 Once is per environment and attempt — pinned by TestGate_ApprovesASecondEnvironment
- [x] 3.4 Only the hub that owns dispatch approves; a failed approval waits on you — pinned by TestGate_InactiveHubApprovesNothing, TestGate_ApproveFailureWaitsOnYou

## 4. Showing what waits

- [x] 4.1 Watcher lists waiting runs with why; repos.yaml environments parsed (internal/releases/releases.go) — pinned by TestWatcher_ListsWhatWaits
- [x] 4.2 Alert once per attempt (internal/hub/alerts.go) — pinned by TestReleasesWaitingAlertsOncePerAttempt
- [x] 4.3 Wire and MCP: ReleaseRepo.waiting round-trips; hud_attention "releases" — pinned by TestWaitingRoundTrips, TestReleasesAttention
- [x] 4.4 Mac menu section, Releases pane, notification pane — pinned by GHHudChecks "release runs waiting on your review"

## 5. Approve and reject by hand

- [x] 5.1 Owner-only RPCs, agent refused at partition and handler — pinned by TestReviewReleaseRun_OnlyAsTheVouchedOwner, TestReviewReleaseRun_OverTheSocket, TestEveryProcedureIsDecidedForTheAgent, TestAgentCheck, TestReviewRelease
- [x] 5.2 Gate.Review reads the run again and refuses one not waiting — pinned by TestGate_Review
- [x] 5.3 CLI `gh-hud release approve|reject` shows, asks, -y — pinned by TestReviewRelease_AsksThenApproves, TestReviewRelease_RejectsByID, TestReviewRelease_DoesntReview, TestRunReleaseReviewUsage
- [x] 5.4 MCP offers no tool for it — pinned by TestMCPToolsLeaveApprovalsOut
