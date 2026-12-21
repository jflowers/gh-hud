---
tag: coverage-strategy
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:54:37Z
identity: coverage-strategy-20261221T135437-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

In gh-hud, a spec-less feature branch that reaches review with substantial new business logic owes Constitution IV a committed coverage-strategy artifact even when de-facto coverage is strong — PR #553 (release-cut) and PR #657 (lean-agents) both hit this. The artifact needs per-path unit vs integration targets (launch, reap, judge, PR-verify), the tests that already pin each layer, declared deferrals, and the CI gate enforcing it; CI already produces coverage.out in ci.yml's test job, so the ratchet is a threshold assertion on that file, not new tooling. Writing it at review time is the cheap fix; PR-body prose does not survive as a reviewable baseline and cannot act as a ratchet for the next change to the same files.
