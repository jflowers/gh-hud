---
tag: go-closures
author: jay-flowers
category: gotcha
created_at: 2026-12-22T20:03:18Z
identity: go-closures-20261222T200318-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

gh-hud: buildHub wires the toolkit's notify through a closure that captures the named return value h before hub.New assigns it (cmd/gh-hud/main.go toolkitNotify). This is safe only because toolkit.NewCoordinator never invokes Notify during construction (it only loads toolkit.json) and every coordinator Run goroutine starts from a live hub (h.Run / h.lateToolkit). The invariant is comment-enforced: adding any construction-time notify call inside NewCoordinator or buildToolkit would nil-panic the hub before h is set.
