---
tag: error-handling
author: jay-flowers
category: pattern
created_at: 2026-12-20T03:21:03Z
identity: error-handling-20261220T032103-jay-flowers
tier: draft
as_of: "gh-hud@993b31a061e750bb2dc82d0da259ece08fc1f7a4"
---

When a coordinator kills a remote step on its own deadline (context.WithTimeout around a Runner.Run), wrap the raw "context deadline exceeded" so the error names the enforced bound — wrapAnsibleTimeout renders "fleet-ansible timed out after 3h: …". A bare deadline error reads as a hang; naming the bound tells the operator the kill was policy, not breakage, and which knob (or constant) to adjust.
