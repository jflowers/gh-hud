---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-17T01:23:23Z
identity: test-coverage-20261217T012323-jay-flowers
tier: draft
as_of: "gh-hud@98624a3676ab8a4bba11e9bbcd577b2b0f52a73e"
---

In gh-hud's dispatch package, proving a supervisor answer reached Dispatcher.Dispatch without a machine has two equivalent seams: the empty-index errNoTarget refusal ("no dispatch target for <repo>#<num>" — it names the PR ref, so a Contains assertion proves the dispatch ran for the case's PR) and the HumanGate-label refusal. errNoTarget is the established convention (epic_run_test.go's epic start, TestFullsendCaseDispatchGuards' happy-path leg). The true success path — Dispatch returning a Record — still needs a machine-level seam; DispatchIn with testLocalMachine and a real git checkout (identity_test.go:221) is the package's precedent for driving one.
