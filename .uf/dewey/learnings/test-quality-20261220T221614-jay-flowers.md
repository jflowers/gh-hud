---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-20T22:16:14Z
identity: test-quality-20261220T221614-jay-flowers
tier: draft
as_of: "gh-hud@92272ee42cde1dabc6c50de8948d559fdfd6a593"
---

In gh-hud, a new merge gate that delegates to a short-circuiting predicate is vacuous exactly in the context that motivated it: autoMergeActionFor reaches stackedMerge only when RequiredReviews < 1 — the rule-less base where ThreadsRequired is false and ThreadsClear() (`!ThreadsRequired || (Thread == 0 && BotThread == 0 && !ThreadsMore)`, internal/model/item.go) returns true regardless of open threads (gh-hud PR #601, review comment 4995234229). Table rows copied from the sibling matrix's shape — Thread=1 coupled with ThreadsRequired=true (automerge_test.go) — pin the non-vacuous disjunct and pass on both sides of the fix, masking the live failure. When pinning such a gate, derive one killing row per conjunct of the gate's own post-fix contract, in the production shape (short-circuit precondition absent, payload present), and verify each row fails against the unfixed code before calling it a regression test; a row that passes before and after the fix is a masking row, not coverage. Extends the branch-per-row and 'the twin is tested is not coverage' rules (learnings test-coverage-20261216T140705-jay-flowers, test-coverage-20261216T234332-jay-flowers) to vacuous-delegation gates.
