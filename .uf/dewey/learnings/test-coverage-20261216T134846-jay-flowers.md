---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T13:48:46Z
identity: test-coverage-20261216T134846-jay-flowers
tier: draft
as_of: "gh-hud@01864280fbf4756a7218036fb03d9e912e8173ab"
---

In gh-hud's dispatch, a retry layer that mirrors a pipeline's stops must inherit each stop's own caps, per arm — and the test matrix needs a boundary row per arm, not per concept. The stall sweep's stallFix arm checks fullsendFixRounds before retrying a rule /fs-fix, but its stallGateFix arm never checks gateRounds, so a PR whose 3rd gate fix failed to move the head gets a 4th /fs-fix posted autonomously — past the threshold fullsend_gate.go routes through a human-approval proposal ("the next one is yours to approve"). The suite had an "out of /fs-fix rounds" decisions-left-alone row, so the concept was tested and the gate arm still shipped unguarded. When a new arm classifies a state an existing cap also classifies, mirror the sibling arm's guard and add the sibling boundary row in the same change.
