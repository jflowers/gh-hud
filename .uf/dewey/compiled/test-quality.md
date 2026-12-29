---
topic: test-quality
tier: draft
compiled_at: 2026-12-29T15:56:29Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - test-quality-20261213T143029-jay-flowers
  - test-quality-20261215T144010-jay-flowers
  - test-quality-20261216T222121-jay-flowers
  - test-quality-20261216T231651-jay-flowers
  - test-quality-20261220T014244-jay-flowers
  - test-quality-20261220T014248-jay-flowers
  - deduplication-20261225T231739-jay-flowers
  - documentation-accuracy-20261220T040251-jay-flowers
  - fleet-rollout-20261220T032102-jay-flowers
  - go-testing-20261222T215257-jay-flowers
  - nameguard-20261216T195845-jay-flowers
  - parity-testing-20261217T174035-jay-flowers
  - regression-protection-20261218T202632-jay-flowers
  - shell-portability-20261217T171005-jay-flowers
  - test-coverage-20261216T222119-jay-flowers
  - test-coverage-20261217T001458-jay-flowers
  - test-coverage-20261222T232342-jay-flowers
  - test-hermeticity-20261216T194049-jay-flowers
  - test-hermeticity-20261216T212125-jay-flowers
  - test-quality-20261214T193110-jay-flowers
  - test-quality-20261215T144011-jay-flowers
  - test-quality-20261215T194711-jay-flowers
  - test-quality-20261215T225029-jay-flowers
  - test-quality-20261215T225859-jay-flowers
  - test-quality-20261215T232629-jay-flowers
  - test-quality-20261215T233008-jay-flowers
  - test-quality-20261216T135750-jay-flowers
  - test-quality-20261216T141019-jay-flowers
  - test-quality-20261216T141727-jay-flowers
  - test-quality-20261216T142743-jay-flowers
  - test-quality-20261216T142940-jay-flowers
  - test-quality-20261216T195844-jay-flowers
  - test-quality-20261216T222118-jay-flowers
  - test-quality-20261217T000243-jay-flowers
  - test-quality-20261217T000755-jay-flowers
  - test-quality-20261217T012738-jay-flowers
  - test-quality-20261217T012739-jay-flowers
  - test-quality-20261217T171943-jay-flowers
  - test-quality-20261217T183843-jay-flowers
  - test-quality-20261218T155749-jay-flowers
  - test-quality-20261219T220411-jay-flowers
  - test-quality-20261219T220412-jay-flowers
  - test-quality-20261219T224552-jay-flowers
  - test-quality-20261219T230727-jay-flowers
  - test-quality-20261220T013216-jay-flowers
  - test-quality-20261220T032105-jay-flowers
---

# test-quality

## Distinguish a truncated walk from an exactly completed one

When pages and per-item reads share a budget, test both a walk that stops with work remaining and a walk that completes its full window on the last permitted read [test-quality-20261213T143029-jay-flowers]. Assert the distinct fallback for the truncated walk and the ordinary full-window answer for the completed walk, with the recorded call count equal to the bound in both cases; a bare “budget spent” flag cannot distinguish them [test-quality-20261213T143029-jay-flowers].

In gh-hud #325, `TestRerunCheck_StopsAtItsWholeTapReadBound` proves that the tempting next page is never read and the third branch never starts [test-quality-20261213T143029-jay-flowers]. `TestRerunCheck_ZeroMatchesPastTheBoundAnswerTheHonestSpelling` pins the zero-match fallback for a truncated walk, while `TestRerunCheck_AWindowSpentExactlyKeepsTheScopesSpelling` pins the ordinary answer when the last run on the last page uses the final read [test-quality-20261213T143029-jay-flowers].

## Vary the inputs that select switch arms

Make the input that selects a switch arm a per-case field in table-driven tests, and give each arm a positive fixture that selects it and asserts the corresponding result [test-quality-20261215T144010-jay-flowers]. In gh-hud, `TestGateVerdictStands` wrote `"verdict":"APPROVE"` into every result file, so the suite stayed green without positively testing the `REQUEST_CHANGES` → `CHANGES_REQUESTED` automerge gate mapping in `verdictStands` [test-quality-20261215T144010-jay-flowers].

For a closed enum, give every value its own named row, including implicitly rejected values and every state named in the predicate’s doc comment [test-quality-20261215T225029-jay-flowers, test-quality-20261215T232629-jay-flowers]. `TestReviewPostedStanding` covers `APPROVED`, `CHANGES_REQUESTED`, and `COMMENTED` as standing, and `DISMISSED` and `PENDING` as not standing [test-quality-20261215T232629-jay-flowers]. Its fixture uses a review submitted long before the run so the posted-since-start path cannot make a row pass independently of `standing()` [test-quality-20261215T232629-jay-flowers].

Treat a switch default as a guard in its own right: give `TestGateVerdictStands` an unsupported spelling backed by an otherwise matching standing response, so accidentally accepting that spelling changes the outcome [test-quality-20261215T225859-jay-flowers]. The producer can emit `APPROVE_WITH_ADVISORIES`, `INCONCLUSIVE`, and `UNAVAILABLE`, so the fallback is reachable and the test header should not claim coverage for “whatever spelling” the fixtures do not exercise [test-quality-20261215T225859-jay-flowers]. When the reason is displayed to a human or stored as the run’s failure reason, assert the exact message from the row’s inputs or a shared constant such as `noReviewReason`; non-empty only proves that *some* explanation was returned [test-quality-20261215T233008-jay-flowers].

## Derive parity coverage from the direct test table

When one of two implementations has a direct unit table and both share a parity corpus, make the corpus a superset of the direct table’s distinct cases that can be represented in the shared fixture format [test-quality-20261216T222121-jay-flowers]. Generate the shared rows from the direct table or run its inputs through both implementations so coverage stays aligned without relying on manual review [test-quality-20261216T222121-jay-flowers].

The Go and awk sibling-churn grammar illustrates the gap: `TestScalarGrammarHelpers` covered roughly 60 Go cases, but the 26-row parity corpus omitted roughly 20 constructible cases, including empty quoted values, unclosed quotes and quotes followed by garbage, special indicators, `0x7F`, `?`/`:`/`-` prefixes, and backslash escapes [test-quality-20261216T222121-jay-flowers]. The awk decoder could therefore accept `*alias` while Go rejected it, leaving parity tests green even though a shell surface could restore a diff the Go predicate refused [test-quality-20261216T222121-jay-flowers].

Match the production invocation environment as well as the inputs: `runAwkPredicate` should pin `LC_ALL=C` like `restoreSiblingScript` and exercise a valid multibyte UTF-8 scalar [test-hermeticity-20261216T212125-jay-flowers]. An ASCII-only corpus can agree under both locales while character-oriented awk changes the byte operations the decoder relies on [test-hermeticity-20261216T212125-jay-flowers].

After converting embedded awk constants from hex to decimal, exercise both sides of every rewritten boundary: reject overlongs, surrogates, out-of-range values, truncations, and invalid lead bytes, but accept `U+0800`, `U+10000`, and the exact valid lead and continuation bounds [parity-testing-20261217T174035-jay-flowers]. Give each decoder copy its own quoted boundary twins; rejection-only fixtures can miss a transcription error that rejects previously valid input [parity-testing-20261217T174035-jay-flowers].

## Execute failure paths and assert their records

Calling a helper with failing input and checking that a generated script contains the failure mechanism does not execute the specified failure scenario [test-quality-20261216T231651-jay-flowers]. A success-path run can exercise post-restore re-verification only in its passing form, leaving an inverted failure branch undetected [test-quality-20261216T231651-jay-flowers]. Force each failure branch to fire and assert its provenance record, then assert that failure records are absent on success; for DCF-FR-006, those runtime assertions, not string containment, are the acceptance criterion [test-quality-20261216T231651-jay-flowers].

Audit the assertions against the spec’s scenario headings, not the test files: DCF-FR-006 had failure and upkeep record assertions, but the preflight success print and the overlay sweep’s pass-level record were unasserted even though neighboring tests checked restoration and fast-forward [test-coverage-20261216T222119-jay-flowers]. Assert presence and absence on parsed step output; a happy-path restore can leave the initial and re-verification values identical, so neither a successful run nor a search for variable names detects a stale comparison [test-quality-20261217T000243-jay-flowers].

Use a deterministic test double when the real operation cannot reach the intended branch [test-quality-20261217T012738-jay-flowers]. In the sibling-churn case, an ordinary checkout fixture with a tracked symlink is rejected by the churn predicate before restore; a test-local Git shim can instead inject the post-checkout condition or fail the specific status refresh while delegating unrelated calls to real Git [test-quality-20261217T012738-jay-flowers]. If a fixture uses permissions to make checkout fail, account for root at every site that uses it; guarding one chmod-based subtest does not protect another running under the same privileges [test-quality-20261217T012739-jay-flowers].

Make fake failures specific enough to reach the intended guard [test-coverage-20261222T232342-jay-flowers]. In dispatch, blanket SSH failure stops at the earlier auth check, so testing `WriteScript` requires a failure mode that matches only the write; the local CLI status fake likewise needs its own failure mode rather than always reporting success [test-coverage-20261222T232342-jay-flowers]. A table that promises to test every launch leg should enumerate every pre-record guard in execution order and assert its specific outcome, rather than covering only the failures the existing fakes happen to support [test-coverage-20261222T232342-jay-flowers].

## Record ordering across command families

To prove that Ansible runs before apply on each machine, record both command families in one interleaved log or give their entries shared sequence numbers, then assert the full expected sequence or the required order for each machine [test-quality-20261220T014244-jay-flowers, test-quality-20261220T014248-jay-flowers]. Separate call counts do not prove ordering, even with full line coverage, and an exact sequence for just one command family does not establish where the other family’s calls occurred [test-quality-20261220T014244-jay-flowers, test-quality-20261220T014248-jay-flowers].

In gh-hud PR #530, the success test asserted the exact `ansibleCalls` sequence but only counted `applyCalls`, so an apply-before-patch mutant passed every success assertion; the failure test caught the global reversal only incidentally by requiring `applyCalls` to be empty [test-quality-20261220T014248-jay-flowers]. A test named `…BeforeEachApply` should assert that order directly, and a synchronous fake that drives the flow within one poll makes the full interleaved sequence available to assert [test-quality-20261220T014248-jay-flowers].

When a loop promises per-item isolation, use at least two actors and assert setup, work, and cleanup in one log, plus the bookkeeping that spans actors [test-quality-20261219T220412-jay-flowers, test-quality-20261219T230727-jay-flowers]. For `forcePass` in PR #507, pin add → init → diff → revert for each tool, cross-tool `stale_paths` attribution and deduplication, and the accumulated `StaleChecked` list [test-quality-20261219T220412-jay-flowers, test-quality-20261219T230727-jay-flowers]. Exercise the loop’s error returns and drive at least one actual tool through the downstream `fixDrift` verification branch, rather than testing only the helper that consumes the list [test-quality-20261219T220412-jay-flowers, test-quality-20261219T230727-jay-flowers].

Pin intentional call counts separately from ordering: `TestProbeComparesOncePerMachine` requires one comparison per machine, so new range-derived reasons should consume the comparison and error already threaded through `drainReason`, `ansibleReason`, and `recordRange`, not fetch them again [fleet-rollout-20261220T032102-jay-flowers].

## Pin guard boundaries through each caller

For every change that makes one kind of run stop counting, add a neighboring row proving that a similar run still counts [test-quality-20261215T194711-jay-flowers]. For `isRound`, a failed review with a reason other than `noReviewReason` must still consume a round; successful runs and failures with the exempt reason cannot detect a regression that excludes all failed reviews [test-quality-20261215T194711-jay-flowers].

When a guard gains a new input dimension, exercise it through every changed caller as well as at the predicate [test-quality-20261216T141019-jay-flowers]. The task-aware round-limit exemption needs a `stageOf` row with a non-review task and explicit `MaxRounds`, and an `autoRules` assertion for feedback on someone else’s PR in a bound org; direct calls to `noRoundLimit` cannot catch a caller that drops the task dimension [test-quality-20261216T141019-jay-flowers].

Port cap checks and their boundary rows when a retry arm reissues an action already capped elsewhere [test-quality-20261216T141727-jay-flowers]. For the gate-fix retry, assert no post or retry notice at the cap, exactly one retry below it, and that advisory fixes do not count toward `gateRounds` [test-quality-20261216T141727-jay-flowers]. Check the count after retry too: `recordGateFix` updates the matched review’s fix time rather than appending a round [test-quality-20261216T141727-jay-flowers].

When a new execution helper mirrors an existing guard sequence, port the sibling’s guard rows in the same change [test-coverage-20261217T001458-jay-flowers]. Testing `caseAnswer.decision` alone does not cover `dispatchForCase` stopping on a nil train, closed case, changed stamp, or PR missing from the refresh [test-coverage-20261217T001458-jay-flowers]. A dispatcher with no target can still prove the action was reached: the dispatch refusal is distinct from every guard error [test-coverage-20261217T001458-jay-flowers].

Reachability in current production wiring is not the same as an exported contract [test-quality-20261214T193110-jay-flowers]. Test that `Options.Rediscover` preserves the last good index on a nil result as well as on an error; the nil case can regress independently and silently disable auto-dispatch [test-quality-20261214T193110-jay-flowers].

## Make test doubles prove the wiring

Give every automatic action arm a pass-level test, not just a direct detector test [test-quality-20261216T142743-jay-flowers]. A hand-built failure `Stage` gave the stall-run detector the reason it expected, but could not prove that `AutoDispatch` produced that reason, restarted the run, recorded the recovery, emitted the pass and stage notices, or enforced once-per-fingerprint rather than once-per-head behavior [test-quality-20261216T142743-jay-flowers].

A pass-level test can still bypass the reader it is meant to prove [test-quality-20261217T000755-jay-flowers]. Leave the relevant cache entry absent or non-final and assert the reader’s recorded requests: `TestStallSweepFixRun` seeded final fix-run states, so it stayed green when the production read was removed [test-quality-20261217T000755-jay-flowers]. A defensive stub keeps tests hermetic but proves no wiring unless a test checks that it was called [test-quality-20261217T000755-jay-flowers].

Make hermetic hooks per-instance, record their calls, and allow tests to inject errors [test-hermeticity-20261216T194049-jay-flowers]. The unconditional `prepareRules` stub protected the real home directory but could not prove that guarded repos alone invoked the hook or that its error refused dispatch [test-hermeticity-20261216T194049-jay-flowers]. Likewise, a client stub that returns canned responses must inspect the request: assert that `reviewPostedQuery` asks for `headRefOid`, `state`, `url`, and `commit { oid }`, since the canned response can include fields production never asks for [test-quality-20261215T144011-jay-flowers].

## Test generated programs at the right boundary

Use static assertions for dialect constraints the pre-merge platform cannot observe, not as a substitute for branch execution [shell-portability-20261217T171005-jay-flowers, parity-testing-20261217T174035-jay-flowers]. Ubuntu-only CI can run generated text that BSD tools cannot interpret as intended, so reject hex literals in embedded awk and `realpath -e` in generated shell before merge, while keeping the parity corpus as a separate check on the translation [shell-portability-20261217T171005-jay-flowers, parity-testing-20261217T174035-jay-flowers].

Before writing a regex guard over embedded code, enumerate its actual syntactic forms and pin the expected inventory of matches [regression-protection-20261218T202632-jay-flowers]. `TestSiblingChurnAwkPrefixLengths` checked direct substring comparisons but missed assignments followed by comparisons; rejecting zero matches did not expose that partial gap, and the comment claiming every prefix check exceeded what the pattern verified [regression-protection-20261218T202632-jay-flowers].

A runner fake that matches a bootstrap script constant never executes the script’s branches; it cannot show whether a downstream pipeline command masks an upstream failure [test-quality-20261220T013216-jay-flowers]. Validate commit IDs before crossing the runner boundary, and use malformed-input rows to assert that options, refs, and short IDs never reach the runner; shell quoting is not argument validation [test-quality-20261220T013216-jay-flowers].

For a requirement that accepted data remain inert, use a minimal fixture that passes the gate and then assert both the intended result and the absence of unintended effects [test-quality-20261216T222118-jay-flowers]. `TestSiblingDiffNotInterpolated` mixed a valid scalar with a grammar-invalid line, so rejection never exercised the restore with the accepted scalar; the meaningful DCF-FR-008 test checks that restore succeeds and a harmless marker is not created [test-quality-20261216T222118-jay-flowers].

In-place rewrite tests should pin the file boundary as well as the content transformation [nameguard-20261216T195845-jay-flowers, test-quality-20261216T195844-jay-flowers]. An untracked path list can contain symlinks, so refuse links before opening them and use a temp-directory fixture to assert refusal and that the target outside the rewrite subtree remains untouched [nameguard-20261216T195845-jay-flowers, test-quality-20261216T195844-jay-flowers]. Give the target content that would actually be rewritten; an unmatched target stays unchanged even without the guard [nameguard-20261216T195845-jay-flowers].

## Make asynchronous tests deterministic

If a test polls for completion under a deadline, assert the completion condition after the loop and compare the full mutation sequence, not just its first entry [go-testing-20261222T215257-jay-flowers]. `TestWrapUpEpic_ClosePassReadsSnapshotOnce` could wait out the deadline and still pass on the initial mutation, whereas `TestWrapUpEpic_ClosesReleasePiece` asserts that release completed and checks the complete log [go-testing-20261222T215257-jay-flowers].

For a polling loop whose decision depends on time, inject the clock and step the loop explicitly [test-quality-20261217T171943-jay-flowers]. In gh-hud PR #462, an unbuffered `ticks` channel and a `checked` callback turn each poll into a handshake: send a tick, then wait for the acknowledgement or the result [test-quality-20261217T171943-jay-flowers]. Acknowledge every non-terminating check, preserve cancellation during `Verify`, and pin both sides of the settle boundary: no restart at 299ms, then restart at exactly 300ms [test-quality-20261217T171943-jay-flowers].

Share the machinery across tests: `stepper` owns the cleaned-up context timeout, synchronized fake clock, tick handshake, and result channel, leaving callers to supply scenario settings [test-quality-20261217T183843-jay-flowers]. Assert no verification on first sight, exactly one verification for the rejected binary across later checks, and exactly one more for the replacement after a full settle window [test-quality-20261217T183843-jay-flowers]. Use different file sizes so detection of a replacement does not depend on filesystem timestamp granularity [test-quality-20261217T183843-jay-flowers].

For a timeout, make the fake block until its context is canceled, and put a separate watchdog around the entry point so removing the production timeout fails instead of hanging the suite [test-quality-20261218T155749-jay-flowers]. In PR #492, the instant-returning `fakeScheduler.LiveOn` could not test the timeout in `doDrain`; a blocking fake also allows the test to assert that the timed-out machine stays draining and later machines stay pending [test-quality-20261218T155749-jay-flowers].

Give a TTL cache an instance-local map, injected clock, and configurable TTL so hit, miss, and expiry are ordinary rows rather than tests that sleep or mutate package globals [test-quality-20261216T135750-jay-flowers]. A package-level cache lets one test’s warmed state change another’s result under shuffled execution [test-quality-20261216T135750-jay-flowers].

## Cover every consumer and serialization boundary

When adding a status or state, find every consumer, and add a row beside each consumer’s existing switch tests, including attention slots, alert text, compact labels, and mobile mappings [test-quality-20261216T142940-jay-flowers, test-quality-20261220T032105-jay-flowers]. `RunSuperseded` had core transition coverage but lacked presentation coverage, which let the agents tab ship a truncated label [test-quality-20261216T142940-jay-flowers]. For the `patching` fleet state in gh-hud #530, Go and Android checks did not cover the Swift switch falling through to its default tone; include `GHHudChecks` and the shared fixtures under `testdata/clients/`, and regenerate shared renders with `make client-fixtures` when adding fixture coverage [test-quality-20261220T032105-jay-flowers].

For a field that fans out, enumerate the protobuf conversions in both directions, persisted JSON, and each rendering surface; give each site a fixture row or an explicit round trip [test-quality-20261219T224552-jay-flowers]. Reflection in `TestRoundTrip/Snapshot` catches missing mappings for exported fields on the path it exercises, but it cannot prove a field renders in the TUI or CLI [test-quality-20261219T220411-jay-flowers]. For PR #507’s accepted drift data, extend `TestToolkitDrift` and `TestPrintDrift` with the displayed row and verify the field itself across persistence; a restart test that asserts only count and timestamp cannot catch dropped data [test-quality-20261219T220411-jay-flowers, test-quality-20261219T224552-jay-flowers].

Use the same standard of evidence in release notes: a wire round trip is not proof that every client displays a field [documentation-accuracy-20261220T040251-jay-flowers]. In PR #530, `TestFleetAnsibleNoteRoundTrip` proved transmission of `ansible_note`, but only the Go TUI and `hud_rollout` rendered it; the Android and macOS row models mapped the sibling `drainWhy` but not the new field [documentation-accuracy-20261220T040251-jay-flowers]. Check each client’s row mapping before making an all-client rendering claim [documentation-accuracy-20261220T040251-jay-flowers].

## Scope deduplication gates to the repository

Treat the initial duplicate inventory as a sample, not as the boundary of the merge gate [deduplication-20261225T231739-jay-flowers]. In gh-hud #755, the shellquote inventory searched only `internal/`, but the proof found another verbatim escape in `cmd/gh-hud/toolkit_hub.go` [deduplication-20261225T231739-jay-flowers]. Search all tracked non-test files of the relevant type for the exact literal, and explicitly classify near-misses such as SQL string doubling, YAML scalar validation, and per-character case-pattern escaping [deduplication-20261225T231739-jay-flowers].
