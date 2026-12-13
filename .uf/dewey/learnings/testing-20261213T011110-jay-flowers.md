---
tag: testing
author: jay-flowers
category: gotcha
created_at: 2026-12-13T01:11:10Z
identity: testing-20261213T011110-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "internal/dispatch/upkeep_overlays.go"
  - "internal/dispatch/upkeep_opencode_test.go:107"
---

In gh-hud, TestTrimOpencodeAuto (internal/dispatch/upkeep_opencode_test.go) fails on any dev machine running a live herdr agent: busyDirs() excludes not just live records' dirs but also herdr agents' Cwds and dir|claims, so the generated opencode trim SQL reads "directory NOT IN ('<busy>', '<agent cwd>')" — and the test asserts the exact substring "directory NOT IN ('<busy>')" with the busy dir alone. Verified failing identically at pristine HEAD (c9a8327, Dec 2026) with no working-tree changes; it is environmental, not a regression signal. Also: `make lint` can't run when the golangci-lint on PATH was built with an older Go than the repo's toolchain (go1.26 binary vs 1.27.5 target) — `go vet` is the fallback gate.
