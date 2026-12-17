---
tag: supervisor
author: jay-flowers
category: gotcha
created_at: 2026-12-17T00:15:00Z
identity: supervisor-20261217T001500-jay-flowers
tier: draft
as_of: "gh-hud@c086f7a91b0746472f07ce086016521b36439a53"
---

In gh-hud's supervisor, an answer kind that runs at once makes its settle() approval arm unreachable: runFullsendCase marks dispatch proposals ProposalApplied or ProposalRefused at creation (never Pending), and settle returns early on any non-Pending status — so the arm runs in no test and no production pass, yet compiles green. When adding a new DecisionKind handled as fire-and-forget in the run path, either give settle a reachable producer (a propose-mode pending state) or drop the settle arm; and the test must hand-file the Pending proposal the producers never create (the TestFullsendCase:126-129 hand-filing shape), or the arm ships invisible — the same shape as the stallGateFix gap in learning/test-quality-20261216T142743. Reviewer tell: grep the new Kind across the run paths and settle; if no producer ever files it Pending, the settle arm is dead until proven otherwise.
