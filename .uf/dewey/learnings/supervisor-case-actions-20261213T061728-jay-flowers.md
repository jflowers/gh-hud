---
tag: supervisor-case-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-13T06:17:28Z
identity: supervisor-case-actions-20261213T061728-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "dewey:internal/dispatch/supervisor.go"
  - "dewey:internal/dispatch/supervisor_test.go"
---

In gh-hud's supervisor (internal/dispatch/supervisor.go), an escalate decision that lapses because its case's CaseFacts changed is NOT deleted from decisions.json. pruneDecisions drops only decisions whose checkDecision fails (closed case, unsupported kind, closed/unknown fix PR, oversized decisions); a facts-changed escalate still passes checkDecision, so it is retained between passes — applyDecisions merely leaves it out of tp.live. "Lapses" means not-live (case shows undecided, stage falls back to the bare shared reason), not pruned. A T036 test asserting prune-to-zero after a facts change fails (it kept 1); assert instead: stage falls back, the case reads undecided again, and d.decisions retains the decision with its old shape (options verbatim, empty actions). Contrast TestSupervisorLinkFix, where prune-to-zero works only because the fix PR closed, failing checkDecision. Relevant to supersede/undo-window work (T073) and any test asserting decision retention after staleness.
