# gh-hud — plan: working an issue, or a PR's next step, with Claude Code (issue@claude, feedback@claude, ci@claude, rebase@claude)

The lean agent lets a configured `[agents.<name>]` work an issue with a
Claude Code CLI instead of an opencode session: gh-hud launches `claude`
detached in the item's checkout, on the hub or in a worker's herdr pane, judges its `run-result:` line, and checks
the pull request it names before reporting. The protocol lives in
`internal/lean`; `internal/dispatch/lean.go` is dispatch's side of it.

This plan declares the coverage strategy for that change (constitution
Principle VI). The change shipped without one — PR #657's review flagged
it — so the strategy is declared here, retroactively but before merge.

## Coverage strategy

Every path a lean run can take has a layer and a test that pins it. Slow
tests spawn real child processes; they skip under `-short`.

| Path | Layer | Pinned by |
|---|---|---|
| Launch: `claude` readiness (missing binary, logged out, logged in, unparseable auth output) | unit, fake `claude` on `PATH` | `internal/lean`: `TestReady` |
| Launch: the dispatch readiness gate refuses without a record | integration through `Dispatch` | `internal/dispatch`: `TestLean_RefusedWhenNotReady` |
| Launch: refusal configs (no agent, no binary, log-creation failure, start failure) leave no record | integration through `dispatchLean` | `internal/dispatch`: `TestLean_LaunchFailures` |
| Launch: success pins the record (own process group, 0o600 log under `StateDir/logs`, title, session ID) | integration, live child | `internal/dispatch`: `TestLean_RunsAndFinishes` |
| Reap: a run past four hours gets a group `TERM`, its record says why | integration, live child that traps `TERM` | `internal/dispatch`: `TestLean_StopsRunsPastFourHours` |
| Reap: the stopped-after override in `readLean` (no exit file, termed 143, clean exit) | unit over the finished record | `internal/dispatch`: `TestReadLean_StopsRunsPastFourHours` |
| Reap: a hub that replaced itself still finishes a zombie child | integration, `ForkExec` zombie | `internal/dispatch`: `TestLean_FinishedAfterHubRestart` |
| Reap: a cancelled run waits for the agent, then cleans the checkout | integration, live child | `internal/dispatch`: `TestLean_CancelWaitsForAgent` |
| Judge: result parsing (done, failed, no PR, no line, CLI error, no result event, killed, malformed `run-result:` JSON) | unit over log bytes | `internal/lean`: `TestJudgeLean` |
| Judge: transcripts render the stream-json log | unit over log bytes | `internal/lean`: `TestLeanTranscript` |
| PR-verify: the named pull request is open, updated, and by the operator | unit with a `leanPull` hook | `internal/dispatch`: `TestReadLean_ChecksThePull` |
| Routing: lean tasks are offered only where configured, and placed only on the machines `machines` names (the hub by default) | unit | `internal/dispatch`: `TestLean_OfferedOnlyWhereConfigured`, `TestLean_PlacedOnItsMachines`, `TestLean_RefusedOffItsMachines` |
| Config: agent parsing, refusals (incl. unknown and services machines), repo coverage, machines | unit | `internal/config`: `TestAgents_Defaults`, `TestAgents_Refused`, `TestAgentConfig_Covers`, `TestAgents_Machines`, `TestAgentConfig_RunsOnHubByDefault` |
| Worker: the launcher logs, writes its process group and exit status, scrubs the env, survives a group `TERM` to record 143, and reports a missing `claude` | integration, real `sh`, fake `claude` | `internal/lean`: `TestLauncher_Finishes`, `TestLauncher_Stop`, `TestLauncher_Missing`, `TestProbe_Gone` |
| Worker: launch in a herdr pane, probe-driven finish, pane closed, transcript read over ssh | integration, fake `ssh` and `herdr` that run here | `internal/dispatch`: `TestLeanRemote_RunsInAPaneAndFinishes` |
| Worker: login refusal names the machine; a launcher that never starts closes its pane and leaves no record | integration, fake `ssh` and `herdr` | `internal/dispatch`: `TestLeanRemote_NotLoggedIn`, `TestLeanRemote_LauncherNeverStarts` |
| Worker: cancel stops the process group, records the cancel reason, and discards the checkout; four-hour stop | integration, fake `ssh` and `herdr` | `internal/dispatch`: `TestLeanRemote_Cancel`, `TestLeanRemote_StopsRunsPastFourHours` |
| Worker: every launch-refusal leg (ssh write, herdr server/workspace/tab, pane ready, pane run) refuses, leaves no record, removes the launcher files it wrote, and closes only the pane that existed | integration, fake `ssh` and `herdr` | `internal/dispatch`: `TestLeanRemote_LaunchFailures` |
| Worker: a probe that can't reach the machine leaves the live run untouched; a stop that fails rolls the cancel back | integration, fake `ssh` and `herdr` | `internal/dispatch`: `TestLeanRemote_ProbeFailsRunStays`, `TestLeanRemote_CancelStopFails` |
| Worker: placement through the candidate loop lands on the configured machine; Sessions lists a running agent with no pane | integration, fake `ssh` and `herdr` | `internal/dispatch`: `TestLeanRemote_PlacedByDispatch`, `TestLeanRemote_SessionsShowsRunning` |
| Worker: launcher hardening — refuses a stolen log, private exclusive script writes, hostile env tokens scrubbed, probe kill forms locked (init's group never signalled), dash compatibility | integration, real `sh`, fake `claude` | `internal/lean`: `TestLauncher_RefusesAStolenLog`, `TestWriteScript_PrivateAndExclusive`, `TestUnsetEnv_HostileToken`, `TestProbeScript_KillForms`, `TestProbe_Gone`, `TestProbe_GuardRejectsInitGroup`, `TestProbe_Dash` |
| Worker: shell quoting — a hostile token can't splice a quoted word or a case arm | unit | `internal/lean`: `TestQuote`, `TestCaseTokenSafe`, `TestCasePattern` |
| PR tasks: `tasks` defaults to issues, refuses `review` and unknowns, leaves its input alone; a PR task is offered only when listed | unit | `internal/config`: `TestAgents_Tasks`, `TestAgents_Refused`, `TestAgentConfig_Takes`, `TestCheckAgents_LeavesInputAlone`; `internal/dispatch`: `TestLean_PRTasksOfferedOnlyWhenListed` |
| PR tasks: a prompt per task, an unknown task refused, every prompt clean under nameguard | unit | `internal/lean`: `TestPrompt_PerTask`, `TestPrompt_UnknownTask`, `TestPrompt_NameGuard` |
| PR tasks: `nothing`, threads, model and usage read from the log | unit over log bytes | `internal/lean`: `TestJudgeLean`, `TestJudge_ThreadsModelUsage`, `TestJudge_NoResultNoUsage` |
| PR tasks: the named PR is the item's own; an issue run can't end `nothing` | unit over the finished record | `internal/dispatch`: `TestReadLean_PRTasks` |
| PR tasks: done needs a push, `nothing` with a push is done, a push keeps the pre-run head's commits (fast-forward, rebase, conflict-resolved rebase pass; a dropped commit fails) | unit, real git | `internal/dispatch`: `TestJudgeLeanPush`, `TestDroppedCommits` |
| PR tasks: runs on the PR head and records harness, model, result, PR, end head and usage; done with nothing pushed fails; feedback records its review dispatch and triage round | integration, fake `claude` and `gh`, real git | `internal/dispatch`: `TestLean_CIRunOnThePRHead`, `TestLean_DoneWithoutPushFails`, `TestLean_FeedbackRunLeavesItsRound` |
| PR tasks: never in the auto plan | unit | `internal/dispatch`: `TestAutoPlan_NeverLean` |
| Triage artifact: byte for byte the toolkit's render; every refusal; next free round, 0600, no temp left; no scaffold, no write; the review-thread and issue reads, paged | unit, golden from the toolkit's own renderer, canned `gh` | `internal/dispatch`: `TestRenderTriage_MatchesToolkit`, `TestTriageItems_Refused`, `TestTriageItems_ThreadByLaterComment`, `TestReviewerRole`, `TestWriteLeanTriage`, `TestGHReviewThreads`, `TestGHIssueURL` |
| Record: harness and correlation at launch, result and PR, opencode's model, the fields on the wire | unit | `internal/dispatch`: `TestSetStart_HarnessAndCorrelation`, `TestRunResultAndPR`, `TestJudgeSession_Model`, `TestReviewCorrelation`; `internal/api`: `TestRunHarnessFieldsRoundTrip` |
| Pipelines: `[epics] pipeline` and the runner shorthand by org, every load warning | unit | `internal/config`: `TestPipelineFor`, `TestPipelineWarnings`, `TestRunnerAgentWithoutIssue` |
| Pipelines: a lean piece starts as `issue@claude` with the epic's context and no plan file, its record naming epic, pipeline and prompt | integration, live child, real git | `internal/dispatch`: `TestPipeline_LeanPieceStarts`, `TestPieceNote` |
| Pipelines: a runner that can't run stops the step with no fallback, needs you, and is listed for the alert; no placement is no alert | unit | `internal/dispatch`: `TestPipeline_RunnerUnavailable`, `TestPipeline_NoPlacementIsNoAlert`, `TestPipeline_RunnerBackClearsDown`, `TestPipeline_InvalidSteps`; `internal/hub`: `TestRunnersDownAlertsOncePerReason`, `TestOwnedAlertsTakeRunnersDown` |
| Pipelines: never in the auto plan; only a piece's PR's step goes lean; lean piece runs count and are reviewed, each keeping its verdict | unit | `internal/dispatch`: `TestAutoPlan_LeanOnlyThroughPipelines`, `TestPipeline_LeanRunsCount`, `TestPipeline_LeanRunReview` |

## Declared deferrals

These edges are tracked as issues rather than covered here:

- The `Run.Agent` wire field (proto 31) round-trips through
  `RunToPB`/`RunFromPB` with no per-field test (an unpinned round-trip).
- `leanEnv`'s keep cases (`CLAUDE_CONFIG_DIR`, `CLAUDE_CODE_OAUTH_TOKEN`)
  are asserted by removals only; no test pins what survives.
- The `--append-system-prompt` branch (guarded org rules) is unreachable in
  tests: every fixture uses an unguarded repo.
- `startPieceStep`'s tag of a piece's PR step run with its epic and
  pipeline has no test of its own: starting a real PR step needs the PR
  head checked out through `gh`. Its routing is pinned
  (`TestAutoPlan_LeanOnlyThroughPipelines`), and `tagRun` by the piece
  starts (`TestPipeline_LeanPieceStarts`, `TestPipeline_OpencodePieceTagged`).
- `Transcript`'s agent branches in `finish.go` and the hub-side `taskFits`
  lean mapping run only through the dispatch package's tests, if at all.

## The ratchet

CI's test job already produces `coverage.out`; the Coverage floor step in
`.github/workflows/ci.yml` fails the ubuntu leg when total coverage drops
below the floor. The floor starts at 66.0% — measured 67.1% of statements
on Linux with the CI test flags — so coverage only moves up. Raise the
floor as coverage grows; never lower it to merge.
