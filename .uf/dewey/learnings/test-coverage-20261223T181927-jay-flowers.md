---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T18:19:27Z
identity: test-coverage-20261223T181927-jay-flowers
tier: draft
as_of: "gh-hud@c31d31c110483d7db8112580c2cfa523771a87ef"
---

In gh-hud's internal/dispatch, a new per-status rendering switch whose output feeds Case.Note (Proposal.outcome) needs every branch asserted through reviewCases (the production wiring), and the branch no review_reply test reaches is the common one: settle() sets p.Note only for DecideAnswer, so DecideCommand, DecideDispatch, and escalate approvals all render through the approved-empty-note branch ("you approved: " + summary) — PR #764 asserted the three branches its existing tests drove and left those two unasserted. TestApproveSkipsMovedThreads already drives ProposalRefused end-to-end and is the natural one-line home for the refused-branch assertion. Extends the consumer-switch sweep rule (learning/test-coverage-20261216T140705): enumerate a new switch's branches against the status transitions settle() actually produces, not against the case kinds the existing tests happen to drive.
