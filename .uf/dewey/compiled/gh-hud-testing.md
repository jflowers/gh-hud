---
topic: gh-hud-testing
tier: draft
compiled_at: 2026-12-29T15:50:36Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - gh-hud-testing-20261212T231546-jay-flowers
  - gh-hud-testing-20261213T005453-jay-flowers
  - gh-hud-testing-20261213T023430-jay-flowers
  - agent-allowlist-20261220T192948-jay-flowers
  - agent-operations-20261213T135254-jay-flowers
  - artifact-contracts-20261228T073252-jay-flowers
  - ci-20261212T221338-jay-flowers
  - config-validation-20261228T232206-jay-flowers
  - dependencies-20261226T194135-jay-flowers
  - fixed-width-labels-20261220T203745-jay-flowers
  - gh-hud-20261213T015315-jay-flowers
  - gh-hud-dispatch-testing-20261214T193107-jay-flowers
  - gh-hud-dispatch-testing-20261214T193109-jay-flowers
  - gh-hud-proto-regen-20261213T083640-jay-flowers
  - gh-hud-sanitization-20261225T203505-jay-flowers
  - gh-hud-test-infrastructure-20261213T031548-jay-flowers
  - gh-hud-tooling-20261213T031549-jay-flowers
  - go-build-20261212T221340-jay-flowers
  - go-testing-20261220T225702-jay-flowers
  - go-testing-20261223T215631-jay-flowers
  - gofmt-20261225T222052-jay-flowers
  - hub-20261227T002717-jay-flowers
  - mcp-testing-20261225T223922-jay-flowers
  - opsx-sibling-repos-local-paths-churn-20261216T222233-jay-flowers
  - pane-setup-20261222T212157-jay-flowers
  - path-validation-20261216T195843-jay-flowers
  - preflight-20261215T225050-jay-flowers
  - proto-codegen-20261216T140708-jay-flowers
  - proto-codegen-20261217T172342-jay-flowers
  - protobuf-codegen-20261216T162027-jay-flowers
  - release-cutting-20261220T194658-jay-flowers
  - release-pipeline-20261216T140703-jay-flowers
  - supervisor-run-seams-20261228T222839-jay-flowers
  - test-environment-20261215T224609-jay-flowers
  - test-hermeticity-20261213T063839-jay-flowers
  - test-hermeticity-20261216T163256-jay-flowers
  - test-hermeticity-20261222T212159-jay-flowers
  - test-quality-20261225T193026-jay-flowers
  - testing-20261213T011110-jay-flowers
  - testing-20261222T202636-jay-flowers
  - testing-20261226T175007-jay-flowers
  - testing-20261226T212823-jay-flowers
  - toolkit-manifest-20261219T220410-jay-flowers
---

# gh-hud-testing

## `TestTrimOpencodeAuto` and live agent state

`TestTrimOpencodeAuto` in `internal/dispatch/upkeep_opencode_test.go` no longer depends on live herdr agent state: `Dispatcher.busyAgents` is a per-instance hook, a nil hook uses the real `herdrAgents`, and `newTestDispatcher` supplies a no-agents stub [test-hermeticity-20261216T163256-jay-flowers, go-build-20261212T221340-jay-flowers]. The test now injects one fake herdr agent and asserts the exact two-entry `directory NOT IN ('<busy run>', '<agent cwd>')` list, preserving the strict exclusion check and covering the agent-CWD loop [test-hermeticity-20261216T163256-jay-flowers]. The assertion also pins assembly order—run directories, then agent CWDs, then claims—so a behavior-preserving reorder can fail the test; the hook-error fallback to no agents remains untested [test-hermeticity-20261216T163256-jay-flowers].

### Diagnosing the failure on older baselines

Before the hook was added, the test stubbed the `opencode` binary but did not fake `herdr agent list`, so the verifying agent's own CWD could alter the trim SQL [go-build-20261212T221340-jay-flowers, test-hermeticity-20261216T163256-jay-flowers]. `trimOpencode` got exclusions from `Dispatcher.busyDirs`, which added live herdr agent CWDs and directory claims to the test's fake busy directory [gh-hud-testing-20261213T005453-jay-flowers, testing-20261213T011110-jay-flowers]. The old assertion required `directory NOT IN ('<busy>')` with the closing parenthesis immediately after the fixture directory, so the extra entry triggered “doesn't leave the busy checkout alone” [test-environment-20261215T224609-jay-flowers].

The failure is fast and deterministic under those conditions, and it predates the feature changes: it reproduced both with `supervisor_execute.go` moved aside and in a pristine detached worktree at branch-base `HEAD` [gh-hud-testing-20261212T231546-jay-flowers, gh-hud-testing-20261213T005453-jay-flowers]. Classify it as an environmental failure, not a regression in case-action or supervisor work [gh-hud-testing-20261212T231546-jay-flowers, gh-hud-testing-20261213T005453-jay-flowers]. Run the suite on a quiet machine, or treat only this exact failure as expected while agents are live [gh-hud-testing-20261213T005453-jay-flowers]. Leave the test unchanged in unrelated work, and do not weaken the assertion without a maintainer's decision [gh-hud-testing-20261212T231546-jay-flowers, gh-hud-testing-20261213T005453-jay-flowers].

On an affected baseline, check `herdr agent list` for a live checkout and reproduce with `go test -race -count=1 -run TestTrimOpencodeAuto ./internal/dispatch`; the failure occurs in isolation, without shuffle [gh-hud-test-infrastructure-20261213T031548-jay-flowers, go-build-20261212T221340-jay-flowers, test-hermeticity-20261213T063839-jay-flowers]. Use `git worktree add --detach /tmp/opencode/<name> HEAD` to establish a clean baseline without stashing an in-flight tree; untracked generated files under `android/core/src/main/gen` blocked stash on this host [gh-hud-20261213T015315-jay-flowers]. The isolated failure reproduced at `c9a8327`, and the gannet checkout with five registered sibling workspaces in `.uf/sibling-repos.yaml` also reproduced the single-entry failure on clean `ea8233bb`, both in the full suite and in the dispatch package [testing-20261213T011110-jay-flowers, opsx-sibling-repos-local-paths-churn-20261216T222233-jay-flowers]. The older dispatch suite passed with herdr hidden from PATH, which exercises the no-agents fallback, and it also passed when only `TestTrimOpencodeAuto` was skipped [test-environment-20261215T224609-jay-flowers, test-hermeticity-20261213T063839-jay-flowers]. A completed same-commit CI run passed; a runner cancellation marked “TEST: abandoned” is not evidence of this assertion failure [go-build-20261212T221340-jay-flowers, test-environment-20261215T224609-jay-flowers].

## Local lint toolchain mismatch

The mise-installed `golangci-lint` at `~/.local/share/mise/installs/go/1.26.5/bin/golangci-lint` was built with `go1.26.5` and rejects the repo's Go `1.27.5` target with the error “can't load config: the Go language version (go1.26) used to build golangci-lint is lower than the targeted Go version (1.27.5)” [gh-hud-testing-20261213T023430-jay-flowers]. This blocks `make lint` on the affected host, but CI runs the lint gate with the correct pinned version [gh-hud-testing-20261213T023430-jay-flowers].

For local verification, use `gofmt -l` (`CS-001`), `go vet`, and `go test -race -count=1 -shuffle=on` (`TC-005`) [gh-hud-testing-20261213T023430-jay-flowers]. Treat the mismatch as environmental: do not downgrade the repo's Go version or loosen `.golangci.yml` to accommodate the local linter [gh-hud-testing-20261213T023430-jay-flowers].

`make lint` uses the binary on PATH, while CI pins official `v2.15.0` through `golangci-lint-action` [ci-20261212T221338-jay-flowers]. To match CI, run `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0 run ./...`, which reported zero issues when built with `go1.27.5`, or reinstall that pin with `go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0` using Go at least as new as the module target [ci-20261212T221338-jay-flowers]. For a scoped local check, `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest run ./internal/...` also worked without config or environment changes, building `2.16.0` with `go1.27.5`; narrow the package list when other workers have in-flight changes [gh-hud-tooling-20261213T031549-jay-flowers]. A newer local linter is not a substitute for the CI pin: local `v2.16.0` flagged an unused `bool` result on `runServe`'s `restartInto` closure that CI's `v2.15.0` did not, and a detached worktree at `f65c6c2` proved the finding predated the change [preflight-20261215T225050-jay-flowers]. Establish that branch-point baseline before entering a fix loop for local-only lint findings [preflight-20261215T225050-jay-flowers].

## Dispatch fixtures and synchronization

For TTL-cache tests, change the cached timestamp under its own mutex rather than sleeping or adding a clock seam: `labelplace_test.go` seeds `d.indexCache`, and `localindex_test.go` sets `d.local.at` under `localMu` using `time.Now().Add(-remoteIndexTTL - time.Second)` [gh-hud-dispatch-testing-20261214T193107-jay-flowers]. This keeps tests fast and race-clean at the cost of coupling them to the cache fields [gh-hud-dispatch-testing-20261214T193107-jay-flowers].

`ghws.NewIndex` fixtures have a nil `listed` map, so `Index.Listed` admits every checkout and `Index.Fleet(orgs)` reduces to `InFleet`: the checkout must have `Instance: true` and a case-insensitive owner match [gh-hud-dispatch-testing-20261214T193109-jay-flowers]. Set `Instance: true` on fixtures meant to survive and use a different owner, such as `other@b` in `TestLocalIndexRediscover`, to prove the org filter excludes a checkout [gh-hud-dispatch-testing-20261214T193109-jay-flowers].

A new host-state hook on `Dispatcher` needs both a default stub in `newTestDispatcher` and a test through `dispatchCore`: record calls to prove the hook runs only when armed, inject an error to prove dispatch is refused, and assert that the new `Record` fields reach `d.Runs()` [test-hermeticity-20261222T212159-jay-flowers]. PR #715's `prepareRipwire` hook repeated the `prepareRules` gap: helper tests passed, but no pass-level test armed `RipwireTrial`, so deleting the dispatch gate or losing the trial data could go undetected [test-hermeticity-20261222T212159-jay-flowers].

Use channels for in-process synchronization, but deadline-bounded readiness polling is appropriate for a foreign process without a channel: `TestCancelRun_SignalsLocalRunsRegardlessOfIdentity` uses the established 20ms interval and 10s deadline to wait for a readiness marker, rather than sleeping and assuming the child has installed its TERM trap [testing-20261226T212823-jay-flowers]. For timing assertions, check which side of the bound the fixture controls: in PR #772's `TestDrain_WaitsForLaunchToBeRecorded`, `reserve()` records the ref in `d.starting` before `d.listSessions` blocks, and only `close(gate)` can let the launch complete [go-testing-20261223T215631-jay-flowers]. The 100ms probe can miss a hypothetical early `Drain` return under extreme scheduler load, but it cannot falsely fail correct behavior; issue #825's channel rewrite tightens the test rather than fixing a flake [go-testing-20261223T215631-jay-flowers].

## Wrap-up, MCP, and Toolkit wiring tests

Both `WrapUpRelease` issue-creation POSTs use `repos/<repo>/issues`, so use `wrapGitHub`'s path-based `failOn` arm to let the piece POST succeed and fail the second POST for the epic; mutation-name failures only reach GraphQL mutations such as `addSubIssue` and `addBlockedBy` [go-testing-20261220T225702-jay-flowers]. To make `EnrollEpic` fail inside wrap-up, seed `d.epics` with `acme/tool#202` without a `Release` so the busy check stays clear: the fake numbers the piece #201 and the epic #202, and there is no `ghREST`, `ghPost`, or `ghMutate` seam inside enrollment to drive that failure [go-testing-20261220T225702-jay-flowers]. `Hub.wrappingUp` is allocated lazily by the wrap-up RPC, so a test that writes to it directly must allocate the map under `h.wrapMu`; `TestWrappingRepos_Sorted` also pins `wrappingRepos()` returning nil for an empty map [hub-20261227T002717-jay-flowers].

In MCP tests, `hubtest.Fake` returns `f.Err` verbatim from command methods, so set it to the dispatcher's actual refusal wording to pin what survives Connect into the tool error [mcp-testing-20261225T223922-jay-flowers]. `Snapshot()` on the fake never fails; to test a fetch failure after successful enrollment, serve a test-local `hubCaller` wrapper whose `Fetch` always errors through `mcpClient` and `lazyHub` [mcp-testing-20261225T223922-jay-flowers]. Name enrollment cases `TestMCP_Enroll_*` so both `-run TestMCP.*Enroll` and `-run TestMCP_Enroll` select them [mcp-testing-20261225T223922-jay-flowers].

Toolkit notify wiring in `buildHub` captures the named return `h` before `hub.New`; a command-layer regression test should build the coordinator through `buildToolkit` with a temporary manifest and recording `Notify`, then assert the notice is posted as `AlertToolkit` [testing-20261222T202636-jay-flowers]. A leaf-method test alone stays green if the wiring reverts to OSAScript [testing-20261222T202636-jay-flowers].

## Agent RPC decisions and release behavior

Every `HubService` RPC needs a deliberate agent-token decision: `TestEveryProcedureIsDecidedForTheAgent` requires each procedure to be in exactly one of `lan.go`'s `agentCalls` or `agent_test.go`'s `agentDenied`, and `TestAgentCheck` verifies the token for every allowed procedure [agent-allowlist-20261220T192948-jay-flowers]. Passing CI proves the classification is complete, not that it is appropriate: `SnoozeRelease` was allowed because it only holds work, while `CutRelease` stays denied [agent-allowlist-20261220T192948-jay-flowers].

`withDeadline(ctx, d)` only applies its timeout if the caller has no deadline, so the CLI's shared 5-minute budget prevents the documented 1-minute and 3-minute caps in `Client.ReleasePlan` and `CutRelease` from binding [release-cutting-20261220T194658-jay-flowers]. Give the interactive flow separate phase budgets or start the timeout after confirmation: once `CutRelease` lands, the hub finishes it with `context.WithoutCancel`, so a client timeout can report failure while the release proceeds [release-cutting-20261220T194658-jay-flowers].

At `7729aa2`, `askAgent` delegates config-file guarding to `ensureSupervisorFile` and retry-prompt construction to `retryPrompt`, while `joinRefusals` formats both refusals as “refused: <first>; retry refused: <last>” in the case note [supervisor-run-seams-20261228T222839-jay-flowers]. `agentJSON` parses fences first and only accepts bare JSON when the entire trimmed final message is exactly one object; `checkDecision` and `releaseAnswer.decision` clip overlong summaries to 300 characters with a visible marker rather than refusing them [supervisor-run-seams-20261228T222839-jay-flowers]. `TestRelease20261226ReplayGetsV0_8_1` replays the two recorded answers and must produce `v0.8.1`, not `NoAnswer`; preserve that behavior when changing refusal text, validation order, or the bare-object rule [supervisor-run-seams-20261228T222839-jay-flowers].

## Runtime boundaries and configuration contracts

A config warning that says a setting is ignored needs to match the runtime predicate, not merely the config shape [config-validation-20261228T232206-jay-flowers]. In lean-epic-runner pipelines, `ignoredSteps` warns that a fullsend pipeline's PR-step runner is ignored, but `fullsendOwnsPR` checks whether the PR author is fullsend's coder bot; `startPieceStep` and `stepTask` can honor the named runner for a piece PR authored by anyone else [config-validation-20261228T232206-jay-flowers]. Align the warning or the start path and test the non-bot-author edge [config-validation-20261228T232206-jay-flowers].

`paneSetup` types the permissions export, headless-question variables, supervisor mode, agent-env load, and `OPENCODE_CONFIG_CONTENT` instructions into herdr as one line before the shell is up, so the combined line must fit the 1024-byte tty buffer [pane-setup-20261222T212157-jay-flowers]. An overflow shows up as a 15s `herdrPaneReady` wait-output timeout, not a length error [pane-setup-20261222T212157-jay-flowers]. `TestPaneSetupBot` keeps the bot-plus-org-rules-plus-ripwire fixture under 1000 bytes using the longest observed mise install path; recheck the composed line when adding a segment or running with a longer home or install path [pane-setup-20261222T212157-jay-flowers].

Toolkit manifest `Parse` rejects unknown keys through `toml.Decode`'s `md.Undecoded()`, so an older hub presented with `stale_paths` or `accept_stale` fails the entire load: the drift pass reports “manifest: unknown key” and `gh-hud toolkit` subcommands exit 1 [toolkit-manifest-20261219T220410-jay-flowers]. Upgrade every hub before publishing new manifest keys in the shared dotfiles repo, and record that rollout order in the shipped CHANGELOG or README alongside the keys [toolkit-manifest-20261219T220410-jay-flowers].

## Generated bindings and cross-implementation goldens

Run `make proto` for every proto edit, including comment-only changes: comments appear in the generated Go, Swift, Java, and Kotlin bindings, and PR #356 needed follow-up `374199f` after the initial push failed `proto-check` [proto-codegen-20261216T140708-jay-flowers, release-pipeline-20261216T140703-jay-flowers]. CI's Lint job runs `make proto-check`, which regenerates `internal/api/gen`, `macos/Sources/GHHudKit/Gen`, and `android/core/src/main/gen` with pinned Buf `v1.75.0` and Go plugin tool directives, then checks for byte drift; `make proto-breaking` checks wire compatibility against the PR base [protobuf-codegen-20261216T162027-jay-flowers]. When both gates pass on the head commit, spot-check a platform's field numbers rather than reviewing thousands of generated lines by hand [protobuf-codegen-20261216T162027-jay-flowers].

Run `make proto-check` after the regenerated changes are committed; its `git add -N` changes the index, and its `git diff --exit-code` against HEAD fails by design while expected generated changes are uncommitted [release-pipeline-20261216T140703-jay-flowers, gh-hud-proto-regen-20261213T083640-jay-flowers]. For an uncommitted checkpoint, compare before-and-after hashes around `make proto`, which runs `buf lint` and `buf generate` [gh-hud-proto-regen-20261213T083640-jay-flowers]. On #322 at `c9a8327`, task T048 reproduced Android hash `89cd51e5c035e138c87e556563b3534744a927698b2eb4bf18e75ee3a68bf92f` and the prior combined Go/Android/Swift hash `75f4463c44917875546c3496206cdfafd9e286f13ec946dd047138569a0d964a` [gh-hud-proto-regen-20261213T083640-jay-flowers]. The Android spot-check found `CaseActionKind`, `CaseAction` with `repeated int64 pr_numbers = 4` and Kotlin `prNumbers`, and the `executeCaseAction` and `cancelPendingAction` client methods [gh-hud-proto-regen-20261213T083640-jay-flowers]. On the opencode host used for that check, `rg` was not on the bash PATH; use the dedicated Grep tool there [gh-hud-proto-regen-20261213T083640-jay-flowers].

Byte-for-byte regeneration does not compile Swift: the Mac app workflow in `.github/workflows/mac.yml` is the only Swift compile gate for regenerated bindings, is non-required, and can cancel before any steps run when hosted macOS runners queue too long [proto-codegen-20261217T172342-jay-flowers]. Before merging a proto change, verify the Swift build by rerunning the workflow via `workflow_dispatch` or by running `make mac-check` locally [proto-codegen-20261217T172342-jay-flowers].

For a cross-implementation golden such as `TestRenderTriage_MatchesToolkit`, which pins the Go output to `renderFeedbackTriageArtifact` in `.opencode/lib/feedback-replies.ts`, commit the regeneration script and its exact runtime, working directory, and stdout redirect in a header comment or make target [artifact-contracts-20261228T073252-jay-flowers]. Otherwise the Go test can stay green against a stale golden after the toolkit renderer changes [artifact-contracts-20261228T073252-jay-flowers].

## Output, formatting, and file boundaries

For repo-controlled workflow errors in a one-line check Detail, quote unconditionally with `strconv.Quote` and bound the width: `ciChecksOf` uses `oneLine` for the `ci_checks` parse error in #851, cutting past 120 runes with an ellipsis [gh-hud-sanitization-20261225T203505-jay-flowers]. Quoting marks where foreign text begins and escapes newlines, tabs, ANSI escapes, and Unicode characters an ASCII-only predicate misses, including NEL U+0085, CSI U+009B, and U+2028/U+2029 [gh-hud-sanitization-20261225T203505-jay-flowers]. Go's JSON errors already escape offending controls today, but unconditional quoting is directly testable and does not rely on that behavior; `sanitizeLog` in `internal/releases/plan.go` still uses the ASCII-only predicate and is a separate follow-up [gh-hud-sanitization-20261225T203505-jay-flowers].

When scrubbing untracked files from `git ls-files --others` in agent-controlled worktrees, prevent the rewrite from following symlinks outside the learnings directory; use `lstat`/`O_NOFOLLOW` or reject symlinks in Go before the Perl rewrite [path-validation-20261216T195843-jay-flowers].

With Go `1.27.5`, `gofmt` rewrites adjacent ASCII apostrophes in GoDoc prose into U+201D even inside backtick spans, and `gofmt -l` catches the resulting diff under `CS-001` [gofmt-20261225T222052-jay-flowers]. To document the POSIX escape `'\''` or the empty literal `''`, use a tab-indented GoDoc pre-block as in `internal/shellquote/quote.go`, use an interior comment where appropriate, or reword the prose to avoid adjacent apostrophes [gofmt-20261225T222052-jay-flowers].

PR #575 closed the Agents-tab status truncation gap: `TestShortStatus_FitsTheStatusColumn` pins `shortStatus` labels and padded fit for all seven `dispatch.RunStatus` values, with `agStatusW` widened from 9 to 10 for `superseded` [fixed-width-labels-20261220T203745-jay-flowers]. An over-wide expected row currently panics in `strings.Repeat` before the cleaner assertion fires, and adding a status still requires adding a table row because enum coverage is not enforced mechanically [fixed-width-labels-20261220T203745-jay-flowers].

## Test conventions and review workload

Use descriptive `_Description` suffixes and `t.Run` for table cases to avoid recurring LOW advisories under `TC-003` and `TC-006`; `TestReleaseBranch_ExactAndOverflow` is the suggested shape for the release-branch test [test-quality-20261225T193026-jay-flowers]. Exact error text is the house style even when a string contains OS-specific wording deterministic on Linux CI; the council treats that coupling as a LOW advisory, with `errors.Is(err, os.ErrNotExist)` plus a path check as the portable alternative if a Windows leg is added [testing-20261226T175007-jay-flowers]. To prove the assertion exercises the intended guard, temporarily remove the guard and confirm the test fails with the old opaque error [testing-20261226T175007-jay-flowers].

When tests import `cmp.Diff`, promoting `github.com/google/go-cmp` to a direct requirement is the correct `go mod tidy` result and does not change dependency health: `v0.7.0` and both hashes were already pinned, test-only imports keep it out of the shipped binary, and it remains in the existing vulnerability-check scope [dependencies-20261226T194135-jay-flowers]. `cmp.Diff` is a diff helper used with `t.Errorf`, not an assertion framework replacing it, and gaze recognizes it as a contract check; whether the repo's first direct use satisfies `TC-001` is a Tester convention decision, not a dependency-health defect [dependencies-20261226T194135-jay-flowers].

Treat `context_thrash` on the host model as a workload signal, not a reason to retry the same prompt: the #322 child asked to fix all seven council findings wrote nothing before the three-compaction storm cutoff, and a fallback review over the same 82-file manifest failed the same way [agent-operations-20261213T135254-jay-flowers]. The findings landed when split into one child per concern with named files, offset/limit reads, and ordered work steps; size review and implementation work orders to fit the host context [agent-operations-20261213T135254-jay-flowers].

## Open Conflicts

- One historical account attributes the pristine-baseline failure to enumeration racing writes to the machine's live opencode database from the running session and its children [gh-hud-20261213T015315-jay-flowers].
- Other historical accounts say the test fakes `opencode` and attribute the same failure to deterministic SQL changes from the real `herdr agent list`, without needing a live opencode database race [gh-hud-testing-20261212T231546-jay-flowers, go-build-20261212T221340-jay-flowers, gh-hud-test-infrastructure-20261213T031548-jay-flowers].
