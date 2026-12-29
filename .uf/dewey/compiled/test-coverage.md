---
topic: test-coverage
tier: draft
compiled_at: 2026-12-29T15:54:37Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - test-coverage-20261216T194050-jay-flowers
  - test-coverage-20261216T203228-jay-flowers
  - test-coverage-20261216T231649-jay-flowers
  - test-coverage-20261216T231650-jay-flowers
  - test-coverage-20261216T235452-jay-flowers
  - test-coverage-20261220T185830-jay-flowers
  - test-coverage-20261221T012531-jay-flowers
  - api-contract-20261220T192947-jay-flowers
  - git-staging-20261216T194720-jay-flowers
  - go-testing-20261222T201023-jay-flowers
  - nameguard-20261216T220927-jay-flowers
  - proto-contracts-20261216T233430-jay-flowers
  - regression-protection-20261217T172642-jay-flowers
  - regression-protection-20261217T183334-jay-flowers
  - regression-testing-20261220T203744-jay-flowers
  - round-trip-testing-20261223T195347-jay-flowers
  - test-coverage-20261214T195248-jay-flowers
  - test-coverage-20261215T141817-jay-flowers
  - test-coverage-20261215T193227-jay-flowers
  - test-coverage-20261215T233228-jay-flowers
  - test-coverage-20261216T134846-jay-flowers
  - test-coverage-20261216T134847-jay-flowers
  - test-coverage-20261216T135746-jay-flowers
  - test-coverage-20261216T140705-jay-flowers
  - test-coverage-20261216T142607-jay-flowers
  - test-coverage-20261216T143713-jay-flowers
  - test-coverage-20261216T143714-jay-flowers
  - test-coverage-20261216T162037-jay-flowers
  - test-coverage-20261216T162042-jay-flowers
  - test-coverage-20261216T194048-jay-flowers
  - test-coverage-20261216T200418-jay-flowers
  - test-coverage-20261216T200419-jay-flowers
  - test-coverage-20261216T203229-jay-flowers
  - test-coverage-20261216T212122-jay-flowers
  - test-coverage-20261216T214511-jay-flowers
  - test-coverage-20261216T222148-jay-flowers
  - test-coverage-20261216T225754-jay-flowers
  - test-coverage-20261216T225755-jay-flowers
  - test-coverage-20261216T232903-jay-flowers
  - test-coverage-20261216T233432-jay-flowers
  - test-coverage-20261216T234331-jay-flowers
  - test-coverage-20261216T234332-jay-flowers
  - test-coverage-20261217T001146-jay-flowers
  - test-coverage-20261217T005253-jay-flowers
  - test-coverage-20261217T012323-jay-flowers
  - test-coverage-20261217T161008-jay-flowers
  - test-coverage-20261217T161429-jay-flowers
---

# test-coverage

## Test every executable copy of a shared rule

When a rule has several executable copies, cover every pair: a cross-language equivalence test only guards the pair it actually runs. [test-coverage-20261216T194050-jay-flowers]

In PR #396, `TestScrubPerl` compares the generated Perl scrubber, `nameguard.ScrubPerl`, with Go’s `Scrub`, but that comparison cannot detect drift between the shell ERE `nameguard.Expr` and the Go regexp `nameguard.Pattern`. [test-coverage-20261216T194050-jay-flowers] If `Expr` narrows, the `stillNamed` grep can miss a remaining mention and let the PR proceed even though org CI still fails it. [test-coverage-20261216T194050-jay-flowers] Add a cheap structural check with `strings.Contains(Pattern.String(), Expr)` and a behavioral corpus check that grep under `Expr` finds a match before scrubbing and none afterward. [test-coverage-20261216T194050-jay-flowers]

## Build parity corpora around differences in implementation

For Go and awk/shell predicates that must agree, choose corpus rows by where their validation mechanisms differ: Go uses `utf8.ValidString`, while the awk decoder can accept invalid scalars whose continuation bytes are structurally correct. [test-coverage-20261216T231649-jay-flowers, test-coverage-20261216T235452-jay-flowers] Include 2-, 3-, and 4-byte cases and explicit rows for malformed lead bytes, truncations, surrogate encodings (`ED A0-BF`), values above U+10FFFF (`F4 90-BF`), and overlong encodings (`E0 80-9F`, `F0 80-8F`). [test-coverage-20261216T231649-jay-flowers, test-coverage-20261216T235452-jay-flowers] Give invalid rows an explicit fail-closed expectation for both implementations; agreement on one malformed lead byte or truncated sequence does not show that the shell rejects the other invalid classes. [test-coverage-20261216T231649-jay-flowers, test-coverage-20261216T235452-jay-flowers]

Host execution does not enforce target-dialect portability: gh-hud’s PR CI runs on Ubuntu, while macOS runs post-merge, and a locale-pinned harness still uses the host awk, which can accept syntax BSD awk interprets differently. [regression-protection-20261217T172642-jay-flowers] Add static assertions against the whole generated program to reject nonportable constructs such as hexadecimal awk literals and `realpath -e`, rather than checking only selected replacement sites. [regression-protection-20261217T172642-jay-flowers] After rebasing over the same fix, compare the guards in the merged tree: in PR #460, the new hex-literal regex and `realpath -e` check were weaker duplicates of existing `0x`/`0X` and `realpath -` bans. [regression-protection-20261217T183334-jay-flowers] Keep the broadest guard per concern, or explain why layered guards remain instead of claiming the narrower guard is the only protection. [regression-protection-20261217T183334-jay-flowers]

## Exercise exclusions and fallbacks with fixtures that require them

For each excluded path at each staging call site, use tracked changes that `git add -A` would stage, then assert that the saved tree retains the committed version because the unstage step removed those changes. [test-coverage-20261216T203228-jay-flowers] An ignored path is never staged in the first place, so removing its exclusion leaves the test green; coverage at another call site does not prove that this site passes the right path list. [test-coverage-20261216T203228-jay-flowers]

On Git 2.53–2.56, `git add -A -- . ':(exclude)<path>'` can stage everything else yet exit 1 when the excluded path exists and is ignored; in gh-hud #298, overlay saves failed and backups that ignored the exit status pushed partial results. [git-staging-20261216T194720-jay-flowers] The version-stable `stageAllBut` sequence stages everything, tolerates a failed `git reset -q -- <paths>`, then aborts if `git diff --cached --name-only -- <paths>` still lists excluded paths. [git-staging-20261216T194720-jay-flowers] To make that final check decisive, inject a Git shim via PATH that delegates to real Git except for `reset`; assert the overlay save reports commit failure or the checkout backup reports `BK err add`, and that nothing is pushed. [git-staging-20261216T194720-jay-flowers] Distinguish that regression test from a contract pin: gh-hud #398’s `TestOverlaySave_AddFails` already passed before the shell construct changed because the old code checked the add exit status, so it should not be recorded as red-first. [test-coverage-20261216T203229-jay-flowers]

For diff predicates, use fixtures for each observed diff shape rather than relying on a generator that always emits full-context, single-hunk diffs with `oldStart=1`. [test-coverage-20261216T231650-jay-flowers] Include `oldStart>1` with entry-only context, variants where the key is visible only in committed `HEAD`, and multi-hunk diffs. [test-coverage-20261216T231650-jay-flowers] Appending to an existing YAML list with at least three entries can put the key outside Git’s three-line context window, so a fixture must force attribution to continue into `HEAD` or the fallback can regress to refusing a valid append without failing the suite. [test-coverage-20261216T231650-jay-flowers]

Give each hunk its own `oldStart`, add fail-closed cases where `HEAD` becomes unavailable mid-walk or the walk reaches the start of the file, and run the same corpus through both Go and awk. [test-coverage-20261217T001146-jay-flowers]

## Make selection tests distinguish competing entries

A fixture with one entry per key cannot distinguish last-wins selection from first-wins selection or verify that a result is matched back to the right run by `Piece` and `Started.Equal`. [test-coverage-20261220T185830-jay-flowers] For a retried gh-hud piece, put an older `RunFailed` run and a newer `RunRunning` run with an open PR in the same fixture, then assert that the PR is assigned and that the newer run’s `AssignedPR` is set. [test-coverage-20261220T185830-jay-flowers] Add a draft-epic row that expects no assignment to cover the state guard. [test-coverage-20261220T185830-jay-flowers]

When an explain surface adopts an action surface’s per-command filter, carry over its mixed-scope rows: all-in and all-out fixtures cannot catch an any-cover check or one command borrowing another’s scope. [test-coverage-20261216T233432-jay-flowers] In PR #423, `fullsend-ai/agents` distinguishes the org-scoped commands from repo-scoped `ok-to-test`; a command table with no orgs or repos also remains reachable because `checkComments` warns but keeps it. [test-coverage-20261216T233432-jay-flowers]

## Give every mapped field a value worth checking

For proto round trips and JSON views, populate every field with a non-zero value and assert the entire resulting struct or view; a dropped mapping can still pass `reflect.DeepEqual` when the fixture expects the zero value. [test-coverage-20261221T012531-jay-flowers] In gh-hud PR #608, `TestFleetPatchStateRoundTrip` left `run_failed`, `rollback_failed`, and `error` at zero even though Mac and Android clients branch on those fields; `p.error`, for example, drives the WARN tone and the “Couldn't read” detail. [test-coverage-20261221T012531-jay-flowers] The `hud_status` `patchView` test likewise asserted only 3 of 13 fields, leaving `Concerns` and `Error` unchecked. [test-coverage-20261221T012531-jay-flowers]

In gh-hud, `TestRoundTrip` recursively fills every exported field of `hub.Snapshot` with distinct non-zero values, marshals real protobuf bytes, and reports the first differing path after decoding; nested additions such as `Item.ReviewAsk` and `releases.Repo`’s `Rules` and `Pending` get covered without dedicated converter tests. [test-coverage-20261216T143713-jay-flowers, test-coverage-20261216T143714-jay-flowers, api-contract-20261220T192947-jay-flowers] Add the field, its conversion, and regenerated clients together, and use `TestZeroValuesStayZero` for nil-preservation checks because the reflection filler allocates pointers. [test-coverage-20261216T143714-jay-flowers] Before reporting missing coverage, trace the round-trip harness and behavioral entry points rather than grepping for helper names; review scope and exclusions, for example, are exercised through `TestMarkReadyQueueScope`, `TestAutoWantsAskedReview`, and `TestTaskConfigExcludeRepos`. [test-coverage-20261216T143713-jay-flowers]

Per-RPC messages outside the snapshot do not inherit this coverage: assert every response field over the socket and make sure the fake can supply each one, including `SnoozeReleaseResponse`’s `Until`, which the fake in PR #555 could not set. [api-contract-20261220T192947-jay-flowers] For converter coverage itself, a plain populated struct and a `fromPB(toPB(in))` comparison are enough; zero only fields deliberately omitted from the wire. [round-trip-testing-20261223T195347-jay-flowers] In PR #771, zero-valued inputs to `TestCutRelease_OverTheSocket` left the new `Sha`, `PassedOver`, `Ref`, and `CleanupError` mappings unguarded despite the socket round trip. [round-trip-testing-20261223T195347-jay-flowers]

Generated-code checks do not catch stale assumptions about which responses the server can produce. [proto-contracts-20261216T233430-jay-flowers] When narrowing an RPC’s semantics, search client fixtures for removed states and update them or label them as synthetic renderer inputs; PR #423 made the scope rule on returned comments always met, but a direct macOS renderer fixture still supplied an unmet rule. [proto-contracts-20261216T233430-jay-flowers]

## Pin requests as well as responses

Serialization coverage does not prove fetch-side coverage, and a canned response can populate fields the production request no longer asks for. [test-coverage-20261216T143714-jay-flowers, test-coverage-20261215T141817-jay-flowers] Assert the query text as well as the parsed result: a query-blind stub for `reviewPostedQuery` would still pass if `headRefOid`, `state`, `url`, or `commit { oid }` disappeared from the request. [test-coverage-20261215T141817-jay-flowers]

Look in sibling packages for injectable client seams before writing off the wire layer: `gh.NewWithRunner` and the `cannedGh` pattern let review-ask tests pin the generated GraphQL fields, exact REST arguments, and batch boundary without network calls. [test-coverage-20261216T135746-jay-flowers, test-coverage-20261216T142607-jay-flowers] At that boundary, cover alias-to-result mapping, partial results with an aggregated error, and the permission-cache TTL, not just the pure helpers that consume the results. [test-coverage-20261216T142607-jay-flowers, test-coverage-20261216T162037-jay-flowers] Script rejecting responses as well as accepting ones: a `read` role should omit the PR without error, so deleting the call-site `roleAsks` gate fails even though its unit tests still pass. [test-coverage-20261216T162037-jay-flowers] Give new REST fakes an explicit error mode, too: the fix-run reader should leave the fix run unknown and let timers decide after a read failure, rather than treating all REST errors as test setup failures. [test-coverage-20261216T234331-jay-flowers]

Check that a scope predicate actually has a caller: the review-ask org boundary lived only in the search string while `InReviewAskOrg` went unused. [test-coverage-20261216T162042-jay-flowers] Either enforce the predicate downstream with inside- and outside-org rows or remove the unused predicate and pin the search qualifier where the boundary is enforced. [test-coverage-20261216T162042-jay-flowers]

## Test what each guard prevents

A guard shared across write paths needs a refusal test at each site that independently chooses the repo and text, especially for comments, review bodies, and label descriptions that org CI does not inspect. [test-coverage-20261216T194048-jay-flowers, test-coverage-20261216T200418-jay-flowers, test-coverage-20261216T200419-jay-flowers] Enumerate the call sites and match each to a test that checks `errors.Is(err, nameguard.ErrNamed)`, records zero writes, and has a clean sibling case; a check in `gh.Client.PostFields` cannot stand in for paths using `Dispatcher.mutate` or `botCommandContext` directly. [test-coverage-20261216T194048-jay-flowers, test-coverage-20261216T200418-jay-flowers, test-coverage-20261216T200419-jay-flowers]

For tool-authored text, build the clean case with the production constructor; a hand-written clean string is representative only when production text actually comes from an external author. [nameguard-20261216T220927-jay-flowers, test-coverage-20261216T214511-jay-flowers] In PR #396, `TestFinishEpicRefusesToolNameInGuardedOrgs` stayed green with a hand-set summary even though `epic.FinishSummary` supplied a tool-naming footer that made guarded-org finishes fail every time. [nameguard-20261216T220927-jay-flowers, test-coverage-20261216T214511-jay-flowers] Enumerate every tool-authored constructor in `TestOwnTextsNeverNameTool`, sweep actual posted text where the flow is testable, and update a golden such as `TestFinished` alongside any constructor change that invalidates it. [nameguard-20261216T220927-jay-flowers, test-coverage-20261216T214511-jay-flowers]

A fail-safe row must fail if the guard is deleted, not merely execute the guard before a downstream check returns the same result. [test-coverage-20261215T233228-jay-flowers] For `verdictStands`, return matching standing data alongside a read error to catch a mutant that uses the data anyway, and assert zero query calls for the empty-head short circuit. [test-coverage-20261215T233228-jay-flowers]

## Drive the production wiring and make its arguments observable

When a predicate fans out, add a case to the existing execution test for every changed surface; sibling-churn coverage at preflight did not protect `refuseDirty`, `parseWorkspaces`, or upkeep. [test-coverage-20261216T212122-jay-flowers] Assert exact executed `Did` and `Left` results rather than script substrings, so a restore message emitted for a real edit, failed verification, or dry run cannot masquerade as proof of a restore. [test-coverage-20261216T212122-jay-flowers] Likewise, the helper test for `repoPath` did not protect raw interpolation at the `readFixRun` call sites: pass `acme/a?b` through the reader and assert `repos/acme/a%3Fb/actions/runs?` at the REST boundary, since ordinary repo names distinguish whole-path over-escaping but not raw interpolation. [regression-testing-20261220T203744-jay-flowers]

Drive at least one repeated-pass cache test through `AutoDispatch`, not through a direct reader call with a hand-fed cache; a counting `ghQuery` stub can pin the read before supervision, the once-per-head skip, and the fresh read after a head move. [test-coverage-20261214T195248-jay-flowers] For coordination fixes, drive the production call site too: a live record and an in-flight reservation can make `dispatchCore` refuse before preflight, whereas detecting a reserve/`slotFree` reorder requires holding one start in preflight while the next checks. [test-coverage-20261217T161008-jay-flowers]

For a new supervisor answer kind, assert `dec.Kind` as well as the command, mirror the sibling apply function’s guard and rendering cases, and drive a fake supervisor answer through `runFullsendCase` or `AutoDispatch` to verify apply-versus-pend routing. [test-coverage-20261216T222148-jay-flowers] If a copied defensive branch is unreachable from a normal refresh because the open and fullsend maps come from the same items under one lock, either remove the open entry under `d.mu` in a white-box test and assert the exact refusal, or document that the branch is defensive. [test-coverage-20261216T225755-jay-flowers]

A `HumanGate` refusal naming the label and PR ref, or an empty-index `errNoTarget` refusal naming the PR ref, proves delegation reached `Dispatch` for the intended item; neither by itself proves the task identity or a successful dispatch. [test-coverage-20261216T225754-jay-flowers, test-coverage-20261216T232903-jay-flowers, test-coverage-20261217T005253-jay-flowers, test-coverage-20261217T012323-jay-flowers] Configure only the expected task so the wrong task gets a distinct no-command error instead of reaching `errNoTarget`, or record and assert the task, ref, and auto arguments directly. [test-coverage-20261217T005253-jay-flowers] For a successful dispatch that returns a record, use a machine-level seam such as `DispatchIn` with `testLocalMachine` and a real checkout. [test-coverage-20261217T012323-jay-flowers]

## Cover branches, boundaries, and retries independently

Treat a table as a branch inventory: when redesigning it, retain the answered-threads-without-changes-requested row for `feedbackWords` and assert the user-facing `Detail`, not just rule agreement. [test-coverage-20261215T193227-jay-flowers] When adding a `RunStatus`, audit each consumer and extend the derivation, notification, run-detail, Agents-tab, and automerge-hold matrices where the new value is reachable; document why consumers that cannot see it need no row. [test-coverage-20261216T140705-jay-flowers] A coverage profile without an enforced threshold will not fail the build when a rewritten branch stops running in tests. [test-coverage-20261215T193227-jay-flowers, test-coverage-20261216T140705-jay-flowers]

Give each independent detector trigger its own row through the consuming entry point: the chore rule needs both a chore-title row and a `dewey-distill/` branch row with a non-chore title, not just unit tests of `IsChore`. [test-coverage-20261217T161429-jay-flowers] Give symmetric retry arms separate rows as well: seed a failed gate fix run and drive `AutoDispatch` so the test can catch a reversed retry flag, dropped due time, or omitted gate fix-post read. [test-coverage-20261216T234332-jay-flowers] Test each arm at its own cap: the rule arm’s `fullsendFixRounds` boundary does not prove the gate arm honors `gateRounds` and leaves the next retry for human approval. [test-coverage-20261216T134846-jay-flowers]

When detection and action are split, drive each autonomous recovery arm through the pass entry point, checking both the retry and its once-only guard. [test-coverage-20261216T134847-jay-flowers] A hand-built stage bypasses the reason contract between `stageOf` and `stallOf` and cannot prove that `recoverStall` dispatches a run restart. [test-coverage-20261216T134847-jay-flowers] For multi-pass close retries, PR #711’s helper polls `closingPiece` under `d.mu` with a five-second deadline: `updateTrain` sets the marker synchronously, and clearing it shares a critical section with the state update and `saveEpicsLocked`, so the next pass can safely inspect fields and `epics.json` under the race detector. [go-testing-20261222T201023-jay-flowers]
