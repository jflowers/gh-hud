---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T20:17:29Z
identity: test-coverage-20261220T201729-jay-flowers
tier: draft
as_of: "gh-hud@937168684d6b580309aa76394517de2d7d42e661"
---

In gh-hud reviews, a branch name matching no tier pattern (specs/NNN-*, opsx/*, quick/*) is the leading indicator that a change skipped spec routing, so the Constitution IV coverage-strategy artifact cannot exist — and strong de-facto coverage (go test -race -shuffle=on green, table-driven refusal arms at every layer) does not substitute, because without documented per-layer targets there is nothing to ratchet and no test-to-requirement traceability. Verify mechanically: glob specs/ and openspec/changes/ against the branch and the diff's touched paths; absence plus new code is CRITICAL per the severity pack's Tester row. The honest pre-merge remediation is a retroactive openspec/changes/<name>/ whose design carries the per-layer strategy — each layer's target, the named enforcement gate (make ci runs tidy+proto-check+lint+go test -race -shuffle=on+vuln; make mac-check runs the Swift GHHudChecks harness), a scope-bullet-to-test-name traceability map, and an explicit inventory of uncovered branches each marked cover-or-accept.
