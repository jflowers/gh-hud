---
topic: review-dispatch
tier: draft
compiled_at: 2026-12-29T15:52:23Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - review-dispatch-20261216T162030-jay-flowers
  - review-dispatch-20261216T194725-jay-flowers
  - review-dispatch-20261220T192946-jay-flowers
  - review-dispatch-20261221T152740-jay-flowers
  - address-feedback-20261220T235242-jay-flowers
  - council-input-local-ahead-of-pr-20261228T222837-jay-flowers
  - dependency-pinning-20261224T214509-jay-flowers
  - dispatch-20261216T222149-jay-flowers
  - dispatch-20261220T201429-jay-flowers
  - dispatch-20261220T215014-jay-flowers
  - dispatch-20261227T002713-jay-flowers
  - dispatch-20261228T212510-jay-flowers
  - dispatch-rounds-20261216T135741-jay-flowers
  - gh-hud-config-20261225T214732-jay-flowers
  - gh-hud-review-20261225T203509-jay-flowers
  - go-20261225T213507-jay-flowers
  - opsx-escape-deferred-delete-ref-20261226T224528-jay-flowers
  - opsx-sibling-repos-local-paths-churn-20261216T222235-jay-flowers
  - release-dispatch-20261223T193244-jay-flowers
  - release-dispatch-20261223T215908-jay-flowers
  - release-dispatch-20261224T174410-jay-flowers
  - releases-20261226T173618-jay-flowers
  - review-dispatch-20261213T135257-jay-flowers
  - review-dispatch-20261215T225929-jay-flowers
  - review-dispatch-20261223T210359-jay-flowers
  - review-dispatch-20261224T221026-jay-flowers
  - review-dispatch-20261226T175008-jay-flowers
  - review-dispatch-20261226T212821-jay-flowers
  - review-process-20261221T135438-jay-flowers
  - review-queue-20261217T172343-jay-flowers
  - uf-unleash-20261216T194723-jay-flowers
  - uf-unleash-20261225T193026-jay-flowers
  - uf-unleash-quick-tier-20261225T214729-jay-flowers
  - workflow-20261221T012530-jay-flowers
---

# review-dispatch

## Validate against the PR base, not the working tree

When reviewing stacked gh-hud PRs on `release-*` slice branches, the local working tree can predate the PR’s base, so filesystem reads may miss both the PR’s changes and slices already merged into its base [review-dispatch-20261220T192946-jay-flowers]. Check the diff manifest’s changed-file list first: a file absent from the diff is unchanged between base and head, but its working-tree copy may differ; for a modified file, use the diff’s context lines to verify the base state [review-dispatch-20261220T192946-jay-flowers]. In PR #550, the working tree lacked both slice 1’s `cut.go` and slice 2’s `release_due.go`, even though the PR base already contained slice 1 [review-dispatch-20261220T192946-jay-flowers].

Even when a manifest-delivered review checks out the PR base, it does not check out the head: verify head structure from the added lines in the diff hunks, and use context lines to anchor what was already present [review-dispatch-20261223T210359-jay-flowers]. In gh-hud PR #770, a working-tree grep that found no `RunUsage` in generated code described the base, not a generation failure at the head [review-dispatch-20261223T210359-jay-flowers].

## Capture the complete change at the intended head

Choose the review input by the revision that needs approval, not by whether a PR exists [council-input-local-ahead-of-pr-20261228T222837-jay-flowers]. After an unpushed red-CI fix, use `capture_review_diff` in base mode with local input: kind `local`, `pr_number` null, and `head_sha` equal to local HEAD [council-input-local-ahead-of-pr-20261228T222837-jay-flowers]. PR input freezes the remote `headRefOid`, which would have sent reviewers to the pre-fix commit that failed Gaze; local input reviewed the fix and recorded the SHA that `/uf.unleash` needed to recognize code review as complete [council-input-local-ahead-of-pr-20261228T222837-jay-flowers]. That dispatch also passed green `make ci`, Gaze below the threshold-15 gate, and `vibe-check diff --gate` returning `APPROVE` in `pre_flight_results`; the council returned 6/6 approvals with no findings or advisories [council-input-local-ahead-of-pr-20261228T222837-jay-flowers].

For an intentionally uncommitted quick-tier change, uncommitted-local input can be the correct scope: gh-hud defaults to `master`, but `resolve_base_ref` only tried `upstream/main`, `origin/main`, and `main`, so the saved review captured modified tracked files with `uncommitted: true` and both base and head at current HEAD [review-dispatch-20261215T225929-jay-flowers]. In this mode, `capture_review_diff` assembles tracked changes plus untracked or ignored files under the feature directory only; untracked implementation files elsewhere do not appear in the diff or manifest [review-dispatch-20261213T135257-jay-flowers, review-dispatch-20261224T221026-jay-flowers, review-dispatch-20261226T212821-jay-flowers].

Before capture, stage new source files or mark them intent-to-add with `git add -N <source dir>`, then compare the manifest’s file list against `git status --porcelain`; if anything is still missing, name each file in the walkthrough with a pointer for reviewers to read it in the workspace [review-dispatch-20261213T135257-jay-flowers, review-dispatch-20261224T221026-jay-flowers, review-dispatch-20261226T212821-jay-flowers]. The workspace fallback let the council read five omitted core files in gh-hud #322, but the first release-walkback-observability capture missed 9 of 24 files, and the first `opsx/lean-verify-process-identity` capture missed 11 files under `internal/dispatch/` while including the spec artifacts [review-dispatch-20261213T135257-jay-flowers, review-dispatch-20261224T221026-jay-flowers, review-dispatch-20261226T212821-jay-flowers].

## Verify oversized generated diffs through CI

In manifest-delivered reviews, a `read_diff_chunk` response that exceeds the harness’s roughly 90 KB inline display limit, such as a regenerated `hub.pb.go` chunk, is elided and saved as a single-line JSON record in a tool-output file [review-dispatch-20261216T162030-jay-flowers]. Grep fails on that record with “Ripgrep JSON record exceeded 65536 bytes,” Read truncates the giant line, and Task delegation from a child reviewer session may hit the subagent depth limit [review-dispatch-20261216T162030-jay-flowers]. For oversized generated-code chunks, verify consistency through the CI regeneration gate (`proto-check`) and compilation rather than trying to read the chunk inline [review-dispatch-20261216T162030-jay-flowers].

In gh-hud, `make proto-check` diffs all three generated trees and runs in CI; supplement it by spot-checking readable sibling hunks such as Swift, Java, and Kotlin [review-dispatch-20261223T210359-jay-flowers].

## Supply preflight evidence the diff cannot show

If Phase 1b cannot spawn `gaze-reporter` because the child session has reached the subagent depth limit, reuse the preflight coverage profile and run `gaze crap ./internal/dispatch/ --coverprofile=coverage.out` directly [review-dispatch-20261226T175008-jay-flowers]. Filter target-inference warnings from scoped analysis of the whole-repo profile and pass along the per-function CRAP and coverage rows; this informational step does not require the external AI adapter used by `gaze report` [review-dispatch-20261226T175008-jay-flowers]. If the report adapter is available and a Markdown report is useful, `gaze report ./internal/dispatch --format=markdown --coverprofile=coverage.out` is also a direct fallback; the package argument does not accept a `...` suffix [review-dispatch-20261215T225929-jay-flowers]. A live `herdr` agent can make `TestTrimOpencodeAuto` fail in the workspace; rerunning with `herdr` hidden from `PATH` reproduced the CI environment and confirmed the failure was environmental [review-dispatch-20261215T225929-jay-flowers].

For defense-in-depth fixes, include evidence of happy-path compatibility, the result of checking that the regression test fails when the fix is removed, and the alternatives rejected in the design [opsx-escape-deferred-delete-ref-20261226T224528-jay-flowers]. For gh-hud #850, read-only probes documented how `gh` and GitHub handled `%2F` in the ref namespace, while the valid tag `v1.10.0` escaped to itself and left the wire path unchanged [opsx-escape-deferred-delete-ref-20261226T224528-jay-flowers]. The design recorded D1–D4, rejected whole-branch escaping, and tracked `ForceRef` separately; spec review cleared with five reviewers, eight LOW advisories, and no blockers, and code review cleared with six reviewers and no findings, both on the first iteration [opsx-escape-deferred-delete-ref-20261226T224528-jay-flowers].

## Consolidate despite an isolated reviewer failure

In a 7-run `/uf.review-council` panel, one failed reviewer does not warrant redispatch before consolidation if at least one successful structured assessment exists [review-dispatch-20261216T194725-jay-flowers]. Consolidate first, then report the failed run’s agent, run ID, finish reason, and token counts alongside the verdict [review-dispatch-20261216T194725-jay-flowers].

On a roughly 1,100-line inline diff, the host-fallback `divisor-testing` reviewer ran without an advisor-selected model, consumed 103,254 input tokens, and returned no final text with finish reason `length`, resulting in a retryable `child_empty_response` [review-dispatch-20261216T194725-jay-flowers]. The council treated that run as terminal, informational, and non-voting, then used the six successful assessments to produce the authoritative calculated assessment and retain the `APPROVE WITH ADVISORIES` verdict [review-dispatch-20261216T194725-jay-flowers].

## Carry unresolved findings into re-review

When re-reviewing a head that responds to an earlier review, reconcile the full prior finding list—including findings in the review body—against the fix commits and filed issues, then resubmit any findings left unadjudicated [review-dispatch-20261221T152740-jay-flowers]. In gh-hud PR #657, eleven inline MEDIUM findings became tracking issues #663–#673, but the body’s MEDIUM finding about an opaque CLI-failure reason in lean run judging was neither fixed nor filed and would have been lost when the fix commits superseded the prior review [review-dispatch-20261221T152740-jay-flowers].

Use the filed issue numbers as the source of truth when checking a retroactive OpenSpec proposal’s “Not changing” list [workflow-20261221T012530-jay-flowers]. The proposal for gh-hud PR #608 listed five of six filed follow-ups and omitted the patch-reader teardown race (#644), leaving no record in the spec that waiting for the in-flight `readPatchStates` goroutine was deliberately deferred [workflow-20261221T012530-jay-flowers].

## Adjudicate process findings on verified facts

For a CRITICAL finding about a missing process artifact or incorrect tier routing, check `specs/`, `openspec/changes/`, and the branch pattern against the repository’s MP-007/MP-008 before weighing author preference [address-feedback-20261220T235242-jay-flowers]. In gh-hud PR #608, no spec covered the roughly 630-line change or its new wire contract, and comparable changes used OpenSpec; Constitution IV required resolution before implementation, so minimal retroactive capture was the proportionate ACCEPT path [address-feedback-20261220T235242-jay-flowers]. Strong CI and tests can mitigate the risk but do not satisfy a missing MUST; reserve AUTHOR-DECIDES for SHOULD-level requirements and judgment calls [address-feedback-20261220T235242-jay-flowers].

Check supporting claims independently with `fetch_pr_checks` on the PR head and with the on-disk config before acting on or repeating them [review-process-20261221T135438-jay-flowers]. In gh-hud PR #657, the Gaze AI Report had passed on the head despite the review’s claim that it was skipped, while `.uf/preflight.yaml` really did contain `checks: []`; correcting the Gaze claim did not change the finding that the coverage-strategy artifact and coverage ratchet were missing [review-process-20261221T135438-jay-flowers].

## Preserve approvals and resume from durable state

After an approving `/uf.unleash` code review, carry non-blocking advisories into the final report and PR rather than fixing them mid-pipeline: a new commit changes HEAD, makes the recorded approval stale, and forces re-review on resume [uf-unleash-20261225T193026-jay-flowers]. On gh-hud #851, all six reviewers returned `APPROVE WITH ADVISORIES` on iteration 1 for the +78/-5 parse-error fix [gh-hud-review-20261225T203509-jay-flowers]. The one LOW advisory was reported rather than fixed: `TestOneLine_FoldsControlsAndBoundsWidth` covered the 120-rune bound directly, while a follow-up in `TestCIChecksOf_ParseErrorIsOneLine` could exercise a longer `json.Unmarshal` error through to the release check’s Detail [gh-hud-review-20261225T203509-jay-flowers].

After an interrupted run, re-anchor on `get_progress`, `parse_tasks`, and `detect_resume`, then resume only the first incomplete step [uf-unleash-20261216T194723-jay-flowers]. Spec-mode approval requires clean spec artifacts: untracked files under `openspec/changes/<name>/` invalidated iteration 2’s spec approval even though all 11 implementation tasks and the matching-head code review were complete [uf-unleash-20261216T194723-jay-flowers]. The replacement spec review advanced to iteration 3, because dispatch refuses to reroll recorded iterations or start a new one while prior findings are undecided; its `APPROVE WITH ADVISORIES` verdict bypassed per-finding adjudication and resumed at retrospective and demo without rerunning completed steps [uf-unleash-20261216T194723-jay-flowers]. Cite recorded human escalation decisions via `human_decision_ref`, and write the fresh outcome under additive checkpoint keys so the shallow merge does not overwrite prior records [uf-unleash-20261216T194723-jay-flowers].

A prompt-only implementation that runs a full Go test suite can outlast the default 600s delegation limit; in gh-hud #682 the edits were done, but the child was killed during verification before committing or recording the implementation checkpoint [uf-unleash-quick-tier-20261225T214729-jay-flowers]. Treat a retryable `DELEGATE_FAILED` as a cue to inspect the tree and re-delegate with an explicit timeout such as the 1800000ms prompt-only bound and a resume prompt describing the existing edits [uf-unleash-quick-tier-20261225T214729-jay-flowers]. Before trusting that diff, search for `if false`, `TEMP`, and debug markers: the interrupted deletion check left the production accessor disabled, and tests that set the option directly did not catch that the configured `lean_max_run` would be ignored [uf-unleash-quick-tier-20261225T214729-jay-flowers].

## Verify dispatch state transitions and retry safety

Trace how proposals enter the pending state before reviewing new settlement cases [dispatch-20261216T222149-jay-flowers]. In gh-hud, `runFullsendCase` applies the `fullsend_pr` answer kind `DecideDispatch` without approval and sets `ProposalApplied` or `Refused` before insertion, so a `settle()` branch for that kind cannot be reached through normal Approve or Reject handling [dispatch-20261216T222149-jay-flowers]. If the branch is intentional defensive handling, seed a pending proposal using the `TestFullsendCase` append pattern and test it; otherwise remove it, and check the timeout mismatch between `replyPostTimeout` at 2 minutes and the run path’s default 10-minute supervisor timeout [dispatch-20261216T222149-jay-flowers].

A `max_rounds` exemption is bounded only if something consumes the trigger that re-arms the task [dispatch-rounds-20261216T135741-jay-flowers]. Asked reviews post as the hub’s own GitHub login, which `askCandidate` observes via `reviewedAt`, so one ask buys one round and only a fresh mention re-arms it; if the run fails or posts nothing, the last-run-failed gate still stops it [dispatch-rounds-20261216T135741-jay-flowers]. When eligibility depends on the commit of a standing review, distinguish an unknown commit from no review: a null `reviewNode.Commit` otherwise makes `MyApprovalStands()` false and silently requeues no-op reviews [review-queue-20261217T172343-jay-flowers]. Compare the review’s `submittedAt` with the head commit’s date as a fallback, or expose the unknown-commit state in the rule detail [review-queue-20261217T172343-jay-flowers].

Pair an idempotent GitHub mutation with a persisted handled marker, and write the marker only after the mutation returns [dispatch-20261220T201429-jay-flowers]. In `assignFullsendPRs`, replaying `addAssigneesToAssignable` after a crash is a no-op if the assignee is already present, so the next status check can safely persist `fullsendRun.AssignedPR` [dispatch-20261220T201429-jay-flowers]. A failure with `ctx.Err()` under the shared one-minute `followFullsend` deadline consumes no try and leaves the run unmarked; a GraphQL refusal increments persisted `AssignTries` up to the `assignTries=3` cap, then marks the run handled with one give-up epic note [dispatch-20261220T201429-jay-flowers].

For issue creation, scanning `d.epics` under `d.mu` and releasing the lock before network I/O is not enough: overlapping calls and retries after a partial failure can both pass the guard [dispatch-20261220T215014-jay-flowers]. Hold an in-flight marker for the duration of the operation and look for partially created state before retrying writes, such as an existing open issue with the generated title in `WrapUpRelease`; `CutRelease` provides the one-operation-per-repo model [dispatch-20261220T215014-jay-flowers]. One paginated scan can collect matches for all deterministic titles if no earlier write can create a match for a later one; retain the owner and pull-request filters, and scan again only where that independence does not hold [dispatch-20261227T002713-jay-flowers]. In issue #630, combining the separate piece and epic scans would turn two scans of up to 10 pages each into one, but was deferred as a non-blocking follow-up to avoid disturbing verified retry-safety code [dispatch-20261227T002713-jay-flowers].

For panic-safe locking with FR-006’s no-log-under-mutex rule, put the mutation in a helper with `mu.Lock()` and `defer mu.Unlock()`, return the log line or its parts, and log from the caller after the helper returns [go-20261225T213507-jay-flowers]. The `takeQueued` and `queueLeftLineLocked` change in #902 kept the logged-key check-and-delete atomic without leaving the mutex stranded if the mutation panicked [go-20261225T213507-jay-flowers].

## Preserve valid supervisor decisions

With a one-retry budget, refuse substantive errors such as the wrong tag, an unknown case, or too many options, but accept and annotate harmless formatting deviations [dispatch-20261228T212510-jay-flowers]. On 2026-12-26, the correct `release v0.8.1` decision was lost first to a summary longer than 300 characters and then to a missing JSON fence; `agentJSON` now accepts a bare single object via `isSingleJSONObject`, and `clipSummary` clips to 300 runes with `… [clipped]` [dispatch-20261228T212510-jay-flowers]. If both attempts are refused, use `joinRefusals` to surface both causes rather than letting the retry hide the first one [dispatch-20261228T212510-jay-flowers]. Recover incidents from `~/.local/state/gh-hud/supervisor/runs` where available; otherwise reconstruct the replay from the incident narrative and assert that the intended decision stands, as `TestRelease20261226ReplayGetsV0_8_1` does regardless of which attempt succeeds [dispatch-20261228T212510-jay-flowers].

## Review configuration and workspace hygiene end to end

For a new `[dispatch]` duration, follow `dewey_reindex_timeout` through config decoding, reload, and the running dispatcher; gh-hud #682 used this pattern for `lean_max_run` and received 6/6 approvals with no findings [gh-hud-config-20261225T214732-jay-flowers]. Define a documented field with `toml:"-"` and a `Default*` constant in `internal/config` to avoid an import cycle with `lean`, register the key in `dispatchScalars` so `decodeDispatchScalar` rejects values below 1s with a key-specific error, and set the default in `Default()` [gh-hud-config-20261225T214732-jay-flowers]. Add the `diff.go` reload notice, wire `dispatchOptionsWith` into an `Options` field defaulted by `normalizeOptions`, provide an accessor fallback for dispatchers built outside `New`, and list the key in the `options.go` live-reload comment [gh-hud-config-20261225T214732-jay-flowers]. Cover defaults, unset and set values, rejection, and bare integers in `TestLoad*`; pin the diff and notice in `TestChanges` and `TestCheckConfigReloads`; and drive `observeAgents` through the production reap path with a past-cap `ForkExec` child using `Setpgid` and a TERM trap, asserting both the trap file and the dynamic reason `stopped after 2h0m0s` [gh-hud-config-20261225T214732-jay-flowers]. Document the key beside its sibling in the README and record it in the changelog’s Unreleased section [gh-hud-config-20261225T214732-jay-flowers].

For generated workspace churn, follow the narrow, fail-closed Dewey-cache pattern rather than ignoring an entire file [opsx-sibling-repos-local-paths-churn-20261216T222235-jay-flowers]. The gh-hud #299 predicate over `git diff HEAD -- .uf/sibling-repos.yaml` accepts only added list items attributable to `local_paths` by an upward pre-image walk that stops at the first mapping key; it checks scalars against the defined grammar, tolerates CRLF, and treats unavailable diffs, unattributable lines, symlinks, and non-regular files as work [opsx-sibling-repos-local-paths-churn-20261216T222235-jay-flowers]. Wire the exclusion into `dirtyLines` and invoke guarded restoration at every dirty-check surface: Go preflight, `inspectScript`, `overlaySyncScript`, `overlaysScript`, and `upkeepScript` [opsx-sibling-repos-local-paths-churn-20261216T222235-jay-flowers]. Verify path safety before and after restoration, log provenance on success and failure, share a parity corpus between the Go predicate and the shell scripts’ awk twin, and treat diff content strictly as data by using fixed Git arguments and paths without interpolation [opsx-sibling-repos-local-paths-churn-20261216T222235-jay-flowers].

## Verify release dispatch and workflow pins

Classify reusable-workflow pin changes by what actually runs on the bump PR [dependency-pinning-20261224T214509-jay-flowers]. Green PR runs of `pr-scope.yml` and `deps-automerge.yml` verify that the new SHA resolves and the input contract holds, but the `workflow_dispatch`-only release calls to `tag-release.yml` and `mac-app-release.yml` get no such evidence until the next owner-initiated release [dependency-pinning-20261224T214509-jay-flowers]. Report each changed pin as verified at head or deferred to release, rather than treating green PR checks as verification of every pin; gh-hud’s `.uf/sibling-repos.yaml` has `siblings: []` and no clone or cache, so declaring `jflowers/ship` as a sibling would allow review-time inspection of the release-path contract [dependency-pinning-20261224T214509-jay-flowers].

For dispatch at an older commit, create the deterministic `ship/release/<tag>` branch at that commit, dispatch on it, and delete it in a defer with `context.WithoutCancel` and a bounded 30s timeout [release-dispatch-20261223T193244-jay-flowers]. The workflow run pins `head_sha` when created and does not reread the branch, so cleanup can proceed while it runs; if a leftover ref causes HTTP 422 on creation, force-update it to the intended commit so the next cut of the same tag can recover [release-dispatch-20261223T193244-jay-flowers]. Expose deletion failures on every exit path as a non-fatal `cleanup_error` with manual cleanup guidance, rather than turning a successful dispatch into a command failure [release-dispatch-20261223T193244-jay-flowers].

Distinguish “parsed and new enough” from “unreadable” in version-skew checks [release-dispatch-20261223T215908-jay-flowers, releases-20261226T173618-jay-flowers]. The ship pin parser reads a full version ref or a trailing `# vX.Y.Z` comment; an uncommented SHA, a branch ref, or a prerelease such as `@v0.13.0-rc1` produces no readable pin [release-dispatch-20261223T215908-jay-flowers, releases-20261226T173618-jay-flowers]. In PR #771, `OldPin()` treated an unreadable pin like a new-enough one, so a pre-v0.14.0 ship could refuse the older-commit release only after dispatch [release-dispatch-20261223T215908-jay-flowers]. Issue #853 kept the plan passing because ship rechecks in its own preflight, but added `releaseWorkflow.PinUnreadable` so `workflowCheck` discloses the gap even if another pin in the same workflow is readable and new enough [releases-20261226T173618-jay-flowers].

Budget release planning for the worst-case walk, not the old happy-path call count [release-dispatch-20261224T174410-jay-flowers]. PR #771’s `NewPlan` walks first-parent history to the newest green commit up to `maxWalk` 30, matching `GH_SHIP_DEPTH`, with a check-runs and parent lookup per step plus a jobs lookup for cancelled macOS runs [release-dispatch-20261224T174410-jay-flowers]. That can mean 60–90 or more sequential process-spawned API calls against a one-minute client deadline, instead of the old roughly eight calls, with additional exposure to GitHub secondary rate limits that `gh api` does not retry [release-dispatch-20261224T174410-jay-flowers]. Size the deadline to the walk or add server-side progress logs like the `CutRelease` asked/dispatched lines so a deadline error does not look like an unexplained hang [release-dispatch-20261224T174410-jay-flowers].
