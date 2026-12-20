---
tag: agent-allowlist
author: jay-flowers
category: pattern
created_at: 2026-12-20T19:29:48Z
identity: agent-allowlist-20261220T192948-jay-flowers
tier: draft
as_of: "gh-hud@737057e6028fb11cd20558799b5b34fdd94f601d"
---

gh-hud enforces an agent-token decision gate for every HubService RPC: internal/api/agent_test.go's TestEveryProcedureIsDecidedForTheAgent fails unless each procedure appears in exactly one of lan.go's agentCalls or agent_test.go's agentDenied, and TestAgentCheck then vouches the agent token for every allowed procedure. Adding an RPC to agentCalls is itself the tested security decision — when reviewing a new RPC, verify the classification is deliberate (SnoozeRelease was allowed because it only holds work; CutRelease stays denied), not merely that CI passes.
