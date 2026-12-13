---
tag: go-build
author: jay-flowers
category: gotcha
created_at: 2026-12-12T22:13:40Z
identity: go-build-20261212T221340-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "dewey:internal/dispatch/upkeep_opencode_test.go"
  - "dewey:internal/dispatch/upkeep_overlays.go"
  - "dewey:internal/dispatch/herdr.go"
---

In jflowers/gh-hud, TestTrimOpencodeAuto (internal/dispatch/upkeep_opencode_test.go) is not hermetic: busyDirs consults the REAL herdr daemon via `herdr agent list` (herdrRun), which the test does not fake (it only fakes the `opencode` binary). Running `make test` from inside a live opencode/herdr agent session in a checkout makes the daemon report that agent's Cwd, so the trim query's `directory NOT IN (...)` gains the live checkout next to the test fixture and the strict substring assertion "directory NOT IN ('<fixture>')" fails ("doesn't leave the busy checkout alone"). On CI runners no agents exist, so the suite is green there; the same-commit master CI run succeeded. Failure is environmental and self-referential: the test fails precisely because the verifying agent session is busy in the repo. Reproduce: `go test -race -count=1 -run TestTrimOpencodeAuto ./internal/dispatch` while an agent session runs in the checkout.
