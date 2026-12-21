---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-20T23:30:07Z
identity: test-coverage-20261220T233007-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

gh-hud consumer-home sweep check for new per-machine fleet fields: when a new field (e.g. PatchSummary/Patch.Concerns) is wired into every consumer, each consumer's established render-test home needs its own fixture — data-layer tests do not reach it. Sweep by grepping the new field name across every consumer package's *_test.go and check harness. PR #608 covered patchstate_test.go, convert_test.go, mcp_test.go, and even the macOS GHHudChecks harness, yet still missed internal/ui/fleet_test.go (which pins the sibling ansible row with the same render + truncatePlain pattern) and cmd/gh-hud/rollout_test.go's rolloutHub fake — the same sweep gap as PR #530. Beware the false friend: the string "patch: ok lap1 epoch 2026-12-20" in existing assertions is ansible-verdict content (ms.Ansible), not the new patch row, so grepping rendered output text alone can fake the appearance of coverage.
