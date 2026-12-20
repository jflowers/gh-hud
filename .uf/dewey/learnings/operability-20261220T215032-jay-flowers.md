---
tag: operability
author: jay-flowers
category: pattern
created_at: 2026-12-20T21:50:32Z
identity: operability-20261220T215032-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

When a CLI gates a destructive remote operation behind an interactive confirmation, put the deadline on the operation, not the conversation. gh-hud release wraps the y/N prompt and the hub's 2-minute cut in one 5-minute context, so an operator who takes minutes reading the plan leaves the client too little budget — the CLI reports a deadline failure while the hub's detached (context.WithoutCancel) cut dispatches the release anyway: a false failure for an operation that ran. Create the operation's context after the operator answers (or exclude the prompt from the budget), and when a client times out on a detached operation, say the operation may still be running rather than reporting plain failure.
