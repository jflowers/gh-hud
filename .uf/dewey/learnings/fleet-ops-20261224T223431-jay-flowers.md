---
tag: fleet-ops
author: jay-flowers
category: gotcha
created_at: 2026-12-24T22:34:31Z
identity: fleet-ops-20261224T223431-jay-flowers
tier: draft
as_of: "gh-hud@6ebc899112ddf8d08b42d42f0695a80832e1e2ba"
---

A person-gate that holds a machine to prevent a half-move (e.g., static-IP change over ssh) must stay a separate, confirmed action at every surface. Splitting fleet Retry (failed only) and RetryHeld (held only) at the engine layer is not sufficient if the CLI/MCP bundles them behind one retry invocation — the bundle becomes an agent-token bypass of the owner-decides gate and needs a second flag or action name as the confirmation, with messages naming every state change and partial-failure paths reporting what already succeeded.
