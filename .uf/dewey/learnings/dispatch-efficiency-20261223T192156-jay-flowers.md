---
tag: dispatch-efficiency
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:21:56Z
identity: dispatch-efficiency-20261223T192156-jay-flowers
tier: draft
as_of: "gh-hud@bcbbb994450628b8586ffedc7485a4ec8c3f9e83"
---

gh-hud's finishRecord gives readOutcome's subagent walks and the after-run inspection one shared 2-minute context. subagentQuestions (cap 12) and readUsage (cap 50) each traverse the subagent tree independently, and every traversal step is a full `opencode export` subprocess (SSH + temp file remotely; output can be megabytes), so foreground subagents are exported twice per run finish. New sequential export walks on this path must either share the exported session text with existing walks or carry their own bounded sub-context — otherwise deep subagent trees on remote machines starve d.inspect (branch left un-returned, InspectError recorded, Reinspect needed).
