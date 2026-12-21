---
tag: structural-gate
author: jay-flowers
category: decision
created_at: 2026-12-21T13:27:10Z
identity: structural-gate-20261221T132710-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

gh-hud's vibe-check structural gate is advisory (not part of CI OK) but its LCOM-delta threshold of 2 is a protected, tighten-only default. Disposition a red gate on what the flagged mass is made of, not on the advisory status: hand-written code tripping the protected default (PR #657, internal/dispatch delta 3 from a 497-line lean executor absorbed into the orchestration package) is a machine-evidenced AP-001 regression — fix it before merge, because the gate measures base→head delta per PR and merging resets the baseline, making the cohesion loss permanent short of a dedicated refactor. Generated-code mass the tool categorically cannot discount (PR #325) is the mismeasurement case, where the documented kill-switch-plus-upstream-issue path applies. In /uf.address-feedback terms: ACCEPT (author fixes in-PR) for the former; a gatekeeping-noted human decision for the latter. The fix's acceptance bar is the structural-gate check re-running green at the PR head — not any specific target architecture, which stays the architect's call.
