---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-19T23:07:27Z
identity: test-quality-20261219T230727-jay-flowers
tier: draft
as_of: "gh-hud@a2c65e5759c6a8456eb6ac09f7ffd41a2eb5e1f1"
---

A per-item loop over N actors with per-actor setup/cleanup is only regression-pinned by a fixture with N≥2 actors. Single-actor fixtures make every between-actor guarantee unobservable — per-actor revert, cross-actor attribution and dedup, accumulated per-actor state — so collapsing the loop to a batch pass keeps the suite green (gh-hud PR 507 internal/toolkit/drift.go forcePass: for each force-setting tool, add -A → forced init → diff → revert, but every stale fixture set Force on exactly one tool, so nothing could fail when the per-tool isolation was imagined away; same for the loop's error returns, which no fixture drove to failure). When a change introduces a loop whose comment promises isolation ("each tool starts from the same tree"), the pinning fixture must exercise two actors plus the loop's error paths, or the isolation contract has no regression protection. Extends the call-site pinning pattern (learning/test-coverage-20261216T212122) from N call sites to N loop actors.
