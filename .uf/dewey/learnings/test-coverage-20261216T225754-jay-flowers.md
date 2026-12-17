---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T22:57:54Z
identity: test-coverage-20261216T225754-jay-flowers
tier: draft
as_of: "gh-hud@b2853b9302c6c009126df500777b867b6ad29b2e"
---

In gh-hud's dispatch tests, using the HumanGate label as a refusal sentinel proves dispatchForCase passed every guard and reached Dispatch without a machine seam — but the gate fires at the top of dispatchWith (dispatch.go:768) before taskCommand (:776) and candidates (:781), so the sentinel observes the item, never the task: a mutant handing Dispatch the wrong Task survives the suite. The gate error embeds it.Ref() ("owner/repo#N"), so asserting the item ref alongside the label strengthens the sentinel cheaply; pinning the task identity requires a sentinel below taskCommand (a no-machines no-gate run hits errNoTarget, whose message via noPlacement names repo and machines but NOT the task) or a machine-level seam. The dispatch-review contract is otherwise pinned at the answer layer (dec.Command content-checked) and the refusal layer (bad-task error content-checked); the identity mapping between them is the unobserved gap.
