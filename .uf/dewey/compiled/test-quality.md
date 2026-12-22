---
topic: test-quality
tier: draft
compiled_at: 2026-12-22T18:47:59Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - test-quality-20261213T143029-jay-flowers
  - test-quality-20261215T144010-jay-flowers
  - test-quality-20261216T222121-jay-flowers
  - test-quality-20261216T231651-jay-flowers
  - test-quality-20261220T014244-jay-flowers
  - test-quality-20261220T014248-jay-flowers
---

# test-quality

## Distinguish a truncated walk from an exactly completed one

When pages and per-item reads share a budget, test both a walk that stops with work remaining and a walk that completes its full window on the last permitted read [test-quality-20261213T143029-jay-flowers]. Assert the distinct fallback for the truncated walk and the ordinary full-window answer for the completed walk, with the recorded call count equal to the bound in both cases; a bare “budget spent” flag cannot distinguish them [test-quality-20261213T143029-jay-flowers].

In gh-hud #325, `TestRerunCheck_StopsAtItsWholeTapReadBound` proves that the tempting next page is never read and the third branch never starts [test-quality-20261213T143029-jay-flowers]. `TestRerunCheck_ZeroMatchesPastTheBoundAnswerTheHonestSpelling` pins the zero-match fallback for a truncated walk, while `TestRerunCheck_AWindowSpentExactlyKeepsTheScopesSpelling` pins the ordinary answer when the last run on the last page uses the final read [test-quality-20261213T143029-jay-flowers].

## Vary the inputs that select switch arms

Make the input that selects a switch arm a per-case field in table-driven tests, and give each arm a positive fixture that selects it and asserts the corresponding result [test-quality-20261215T144010-jay-flowers]. In gh-hud, `TestGateVerdictStands` wrote `"verdict":"APPROVE"` into every result file, so the suite stayed green without positively testing the `REQUEST_CHANGES` → `CHANGES_REQUESTED` automerge gate mapping in `verdictStands` [test-quality-20261215T144010-jay-flowers].

## Derive parity coverage from the direct test table

When one of two implementations has a direct unit table and both share a parity corpus, make the corpus a superset of the direct table’s distinct cases that can be represented in the shared fixture format [test-quality-20261216T222121-jay-flowers]. Generate the shared rows from the direct table or run its inputs through both implementations so coverage stays aligned without relying on manual review [test-quality-20261216T222121-jay-flowers].

The Go and awk sibling-churn grammar illustrates the gap: `TestScalarGrammarHelpers` covered roughly 60 Go cases, but the 26-row parity corpus omitted roughly 20 constructible cases, including empty quoted values, unclosed quotes and quotes followed by garbage, special indicators, `0x7F`, `?`/`:`/`-` prefixes, and backslash escapes [test-quality-20261216T222121-jay-flowers]. The awk decoder could therefore accept `*alias` while Go rejected it, leaving parity tests green even though a shell surface could restore a diff the Go predicate refused [test-quality-20261216T222121-jay-flowers].

## Execute failure paths and assert their records

Calling a helper with failing input and checking that a generated script contains the failure mechanism does not execute the specified failure scenario [test-quality-20261216T231651-jay-flowers]. A success-path run can exercise post-restore re-verification only in its passing form, leaving an inverted failure branch undetected [test-quality-20261216T231651-jay-flowers]. Force each failure branch to fire and assert its provenance record, then assert that failure records are absent on success; for DCF-FR-006, those runtime assertions, not string containment, are the acceptance criterion [test-quality-20261216T231651-jay-flowers].

## Record ordering across command families

To prove that Ansible runs before apply on each machine, record both command families in one interleaved log or give their entries shared sequence numbers, then assert the full expected sequence or the required order for each machine [test-quality-20261220T014244-jay-flowers, test-quality-20261220T014248-jay-flowers]. Separate call counts do not prove ordering, even with full line coverage, and an exact sequence for just one command family does not establish where the other family’s calls occurred [test-quality-20261220T014244-jay-flowers, test-quality-20261220T014248-jay-flowers].

In gh-hud PR #530, the success test asserted the exact `ansibleCalls` sequence but only counted `applyCalls`, so an apply-before-patch mutant passed every success assertion; the failure test caught the global reversal only incidentally by requiring `applyCalls` to be empty [test-quality-20261220T014248-jay-flowers]. A test named `…BeforeEachApply` should assert that order directly, and a synchronous fake that drives the flow within one poll makes the full interleaved sequence available to assert [test-quality-20261220T014248-jay-flowers].
