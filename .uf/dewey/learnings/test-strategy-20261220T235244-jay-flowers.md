---
tag: test-strategy
author: jay-flowers
category: decision
created_at: 2026-12-20T23:52:44Z
identity: test-strategy-20261220T235244-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

In an address-feedback Tier-2 assessment of a Constitution IV coverage-strategy finding, mechanical verification plus a concrete uncovered-branch inventory is what converts the reviewer's "strong de-facto coverage, nothing ratchets it" into demonstrated harm and settles ACCEPT over AUTHOR-DECIDES. Verify mechanically: glob specs/ and openspec/changes/ against the branch (PR #608: only 001-supervisor-case-actions and two unrelated openspec changes existed), count the diff's hand-written lines against the wire-contract surface, then enumerate what a committed per-arm inventory would have caught — PR #608's held-7d and macOS-7d thresholds with zero execution through readPatchStates, the first-read-failure Summary branch rendering "up to date" for a machine never read, and the unextended internal/ui/fleet_test.go and rollout_test.go render homes. The retroactive openspec/changes/<name>/ ask is the repo's established remediation (PR #553 precedent), so the item is data-driven and proportionate, not an author judgment call.
