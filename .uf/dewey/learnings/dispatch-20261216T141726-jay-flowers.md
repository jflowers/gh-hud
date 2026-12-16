---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-16T14:17:26Z
identity: dispatch-20261216T141726-jay-flowers
tier: draft
as_of: "gh-hud@01864280fbf4756a7218036fb03d9e912e8173ab"
---

Gate /fs-fix rounds (gateRounds=3) are counted as Fix!=nil && !Advisory in two places (fullsend_gate.go:gateStage and gateOverLocked); the stall sweep introduced a third site that omitted the check, allowing a 4th autonomous fix past the human-approval threshold. Extract a shared helper (e.g., gateRoundsOn(ref string) int or fixSpent-style predicate) and reuse it in gateStage, gateOverLocked, and stallOf; add a boundary test row at exactly gateRounds to lock the cap.
