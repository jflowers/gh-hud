---
tag: gh-hud
author: jay-flowers
category: pattern
created_at: 2026-12-30T13:47:16Z
identity: gh-hud-20261230T134716-jay-flowers
tier: draft
as_of: "gh-hud@a2c045827801046c97951a964720bc6ae029e3c5"
---

gh-hud delegation pause (specs/259, FR-019/FR-020): pause enforcement must live at TWO layers, and the observable difference between them is the proposal's status. The gate leg (ShouldDelegate's first leg, via delegationPausedNow) is what makes a paused council agreement "behave as non-delegated": the proposal lands ProposalPending with the verdict recorded and the owner asked (stage "approve: fix in #42?"), the same shape as an escalated verdict. The ApplyGuard seam leg (delegatedPauseRefusal, first in the evaluation order) is only the mid-race catch for a pull landing between the gate's read and the apply — a seam-only enforcement turns owner-asks into ProposalRefused notes ("delegation is paused (…)"), which fails US5 #4's acceptance even though nothing applied. Both readers share the one delegationPausedNow predicate so the gate and guard cannot disagree. Councils still convene while paused — the brake holds the apply, never the deliberation; IsDelegable and liveDelegableKinds stay pause-blind by design. T042 (frozen objection windows) should check for the same two-layer shape: freeze at the advance site, not only at the apply.
