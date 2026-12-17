---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-16T22:21:49Z
identity: dispatch-20261216T222149-jay-flowers
tier: draft
as_of: "gh-hud@a1acecfeb9d2f8a442295cb0527c6c5f9058ddf0"
---

In gh-hud's dispatch package, a fullsend_pr supervisor answer kind that runFullsendCase applies without approval (DecideDispatch) can never reach settle(): runFullsendCase sets ProposalApplied/Refused before the proposal enters d.proposals, so no pending proposal of that kind exists for Approve/Reject to settle. A settle() switch branch added for such a kind is unreachable as wired — either dead code or an undocumented defensive state. Hand-file a pending proposal of that kind (the TestFullsendCase d.proposals-append pattern) to pin the branch's behavior or expose it for removal, and check the context budget: settle gives the same operation replyPostTimeout (2 minutes) where the run path allows the supervisor timeout (default 10 minutes).
