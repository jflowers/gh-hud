---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T23:53:37Z
identity: test-coverage-20261220T235337-jay-flowers
tier: draft
as_of: "gh-hud@858aba1118fd98c84e84effb545d4c47f8e4aaf1"
---

A retroactive coverage-strategy artifact written to settle a Constitution IV "missing strategy" finding must be audited against everything the PR ships, not just the slice that triggered the finding. In gh-hud PR #553, internal/releases/coverage.md remediated the round-1 CRITICAL for the #549 (cut) slice — layer table, gates, #549 traceability, and a not-yet-pinned inventory "filed as #585–#596" — while the same PR also shipped the #550 (release_due) slice: 358 lines of dispatch case lifecycle, due rules, snooze persistence, and macOS wiring, with the PR's deepest test file (release_due_test.go, 284 lines) sitting entirely outside the artifact's rows. The audit that catches this: group the PR's changed production files by feature slice and require each group to have a strategy row, traceability, and inventory coverage — a PR carrying two slices owes two sections or one artifact scoped to both. The same audit catches inventory drift: walk the diff's command-wiring hunks (client request construction, menu-to-parameter mapping, publish() gating) and ask which check fails if a value swaps; when no check fails, the line needs either a pin or an inventory row, and the inventory's "all are filed as follow-up issues" claim must be re-verified against actual issue numbers. Extends learning/test-coverage-20261220T215034 from per-surface inventory derivation to artifact-scope auditing.
