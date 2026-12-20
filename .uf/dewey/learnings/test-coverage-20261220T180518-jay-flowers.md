---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T18:05:18Z
identity: test-coverage-20261220T180518-jay-flowers
tier: draft
as_of: "gh-hud@1b78e7df7203612847096fa8f5cbf242cedcc4d8"
---

In gh-hud, a new struct field fanned out to N consumers needs a test pin per consumer, and the diff's file list enumerates the fan-out. PR #507's Drift.Accepted reached the drift core (deeply tested in stale_test.go), the TUI and CLI renderers (both untested — the per-layer rendering tests that pin the sibling Stale field, internal/ui/toolkit_test.go:176 and cmd/gh-hud/toolkit_test.go:31, were one fixture field away from covering the new loops), and the PB round-trip in internal/api/convert.go (never directly tested; dropping either carry line keeps CI green while macos/android clients silently disagree with local renderings). Extends the per-call-site pinning rule (learning/test-coverage-20261216T212122) from predicates wired into call sites to fields wired into consumers: enumerate the consumers from the diff, then check each against an assertion site before approving.
