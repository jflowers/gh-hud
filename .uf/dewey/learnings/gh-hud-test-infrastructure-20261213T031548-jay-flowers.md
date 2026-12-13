---
tag: gh-hud-test-infrastructure
author: jay-flowers
category: gotcha
created_at: 2026-12-13T03:15:48Z
identity: gh-hud-test-infrastructure-20261213T031548-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327f8461"
evidence:
  - "internal/dispatch/upkeep_opencode.go:82"
  - "internal/dispatch/upkeep_overlays.go:190"
  - "internal/dispatch/herdr.go:390"
  - "internal/dispatch/upkeep_opencode_test.go:107"
---

The TestTrimOpencodeAuto full-suite failure on the hub machine is environmental, not a regression: the test asserts the opencode trim query's `directory NOT IN (...)` list contains only its fixture tempdir, but busyDirs (upkeep_overlays.go:190) folds in the CWDs of live herdr agents (herdr.go:390 `herdr agent list`), and while any herdr agent is working in the repo checkout the query legitimately excludes that directory too. Reproduce with the swarm active; verify with `herdr agent list` showing an agent cwd'd in the repo before touching the test.
