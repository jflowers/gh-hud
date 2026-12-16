---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-16T22:21:21Z
identity: test-quality-20261216T222121-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
---

When twin implementations are kept in lockstep (Go + awk sibling-churn grammar, design.md Decision 5) and coverage splits into a direct unit table for one twin and a shared parity corpus for both, the parity corpus MUST be a superset of the direct table's distinct constructible cases — otherwise the twin with no direct table drifts invisibly on the delta. The sibling-churn suite pinned ~60 Go cases in TestScalarGrammarHelpers while the 26-row parity corpus omitted ~20 constructible arms (empty quoted values, unclosed/trailing-garbage quote forms, alias/tag/directive/@/backtick/block/fold/<< indicators, 0x7F delete, ?/:/- prefixes, backslash escapes), so the ~300-line hand-written awk byte-level decoder could accept *alias where the Go twin rejects it, with the parity suite green — and the shell surfaces would restore a diff the Go predicate refuses. Pattern: generate the parity corpus rows from the direct table where constructible, or feed the direct table's inputs through both twins, so reconciliation is by construction rather than by review.
