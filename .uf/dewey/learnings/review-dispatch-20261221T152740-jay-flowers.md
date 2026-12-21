---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-21T15:27:40Z
identity: review-dispatch-20261221T152740-jay-flowers
tier: draft
as_of: "gh-hud@61e58e08086e438df30dd6f149ae04c617e84f3d"
---

In gh-hud PR #657's re-review, a prior-round body MEDIUM (opaque CLI-failure reason in lean run judging) got neither a fix nor a filed issue while the eleven inline MEDIUMs became tracking issues #663-#673 — with the prior review superseded by fix commits, the unfiled finding would have silently evaporated. When a re-review runs against a head that answered an earlier review, diff the prior finding list against the fix commits and the filed issues, and re-submit the unadjudicated remainder so nothing is lost in the supersession.
