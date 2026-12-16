---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T19:40:50Z
identity: test-coverage-20261216T194050-jay-flowers
tier: draft
as_of: "gh-hud@dbf889d6c6fb302d260ebc1502368588d40186b7"
---

When one pattern lives in several executable copies — a Go regexp (nameguard.Pattern), a shell grep ERE constant (nameguard.Expr), and a regex embedded in a generated perl program (nameguard.ScrubPerl) — lock every pair together, not just one. PR #396's learnings scrub chain: TestScrubPerl compares perl's rewrite against Go's Scrub (locking perl↔Go), but stillNamed greps with Expr, whose drift against Pattern nothing detects; Expr narrowing silently disables the "PR waits when a mention remains" fail-safe while the org CI still fails the PR. Cheap locks: a one-line containment test (strings.Contains(Pattern.String(), Expr)) plus a corpus check that post-scrub text greps empty under Expr and pre-scrub text does not. A cross-language equivalence test only covers the pair it actually executes.
