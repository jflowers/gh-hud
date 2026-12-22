---
topic: test-coverage
tier: draft
compiled_at: 2026-12-22T18:47:35Z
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
---

# test-coverage

## Test every executable copy of a shared rule

When a rule has several executable copies, cover every pair: a cross-language equivalence test only guards the pair it actually runs. [test-coverage-20261216T194050-jay-flowers]

In PR #396, `TestScrubPerl` compares the generated Perl scrubber, `nameguard.ScrubPerl`, with Go’s `Scrub`, but that comparison cannot detect drift between the shell ERE `nameguard.Expr` and the Go regexp `nameguard.Pattern`. [test-coverage-20261216T194050-jay-flowers] If `Expr` narrows, the `stillNamed` grep can miss a remaining mention and let the PR proceed even though org CI still fails it. [test-coverage-20261216T194050-jay-flowers] Add a cheap structural check with `strings.Contains(Pattern.String(), Expr)` and a behavioral corpus check that grep under `Expr` finds a match before scrubbing and none afterward. [test-coverage-20261216T194050-jay-flowers]

## Build parity corpora around differences in implementation

For Go and awk/shell predicates that must agree, choose corpus rows by where their validation mechanisms differ: Go uses `utf8.ValidString`, while the awk decoder can accept invalid scalars whose continuation bytes are structurally correct. [test-coverage-20261216T231649-jay-flowers, test-coverage-20261216T235452-jay-flowers] Include 2-, 3-, and 4-byte cases and explicit rows for malformed lead bytes, truncations, surrogate encodings (`ED A0-BF`), values above U+10FFFF (`F4 90-BF`), and overlong encodings (`E0 80-9F`, `F0 80-8F`). [test-coverage-20261216T231649-jay-flowers, test-coverage-20261216T235452-jay-flowers] Give invalid rows an explicit fail-closed expectation for both implementations; agreement on one malformed lead byte or truncated sequence does not show that the shell rejects the other invalid classes. [test-coverage-20261216T231649-jay-flowers, test-coverage-20261216T235452-jay-flowers]

## Exercise exclusions and fallbacks with fixtures that require them

For each excluded path at each staging call site, use tracked changes that `git add -A` would stage, then assert that the saved tree retains the committed version because the unstage step removed those changes. [test-coverage-20261216T203228-jay-flowers] An ignored path is never staged in the first place, so removing its exclusion leaves the test green; coverage at another call site does not prove that this site passes the right path list. [test-coverage-20261216T203228-jay-flowers]

For diff predicates, use fixtures for each observed diff shape rather than relying on a generator that always emits full-context, single-hunk diffs with `oldStart=1`. [test-coverage-20261216T231650-jay-flowers] Include `oldStart>1` with entry-only context, variants where the key is visible only in committed `HEAD`, and multi-hunk diffs. [test-coverage-20261216T231650-jay-flowers] Appending to an existing YAML list with at least three entries can put the key outside Git’s three-line context window, so a fixture must force attribution to continue into `HEAD` or the fallback can regress to refusing a valid append without failing the suite. [test-coverage-20261216T231650-jay-flowers]

## Make selection tests distinguish competing entries

A fixture with one entry per key cannot distinguish last-wins selection from first-wins selection or verify that a result is matched back to the right run by `Piece` and `Started.Equal`. [test-coverage-20261220T185830-jay-flowers] For a retried gh-hud piece, put an older `RunFailed` run and a newer `RunRunning` run with an open PR in the same fixture, then assert that the PR is assigned and that the newer run’s `AssignedPR` is set. [test-coverage-20261220T185830-jay-flowers] Add a draft-epic row that expects no assignment to cover the state guard. [test-coverage-20261220T185830-jay-flowers]

## Give every mapped field a value worth checking

For proto round trips and JSON views, populate every field with a non-zero value and assert the entire resulting struct or view; a dropped mapping can still pass `reflect.DeepEqual` when the fixture expects the zero value. [test-coverage-20261221T012531-jay-flowers] In gh-hud PR #608, `TestFleetPatchStateRoundTrip` left `run_failed`, `rollback_failed`, and `error` at zero even though Mac and Android clients branch on those fields; `p.error`, for example, drives the WARN tone and the “Couldn't read” detail. [test-coverage-20261221T012531-jay-flowers] The `hud_status` `patchView` test likewise asserted only 3 of 13 fields, leaving `Concerns` and `Error` unchecked. [test-coverage-20261221T012531-jay-flowers]
