---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:46:15Z
identity: test-quality-20261221T134615-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

Lean-agent timeout integrity (4h bound) is deletion-green when all fixtures seed StartedAt=time.Now(): removing the reapLeanLocked Kill(-PID,SIGTERM) branch keeps the suite green. Fix is ForkExec with Setpgid, seed Record 5h old, drive reapLeanLocked with injected now, assert process group received TERM and readLean overrides to 'stopped after 4h'. Same pattern covers parseLeanResult invalid-JSON P0 error return – the LLM's most likely malformed output.
