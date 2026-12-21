---
tag: resilience
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:46:14Z
identity: resilience-20261221T134614-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

Resource-exhaustion guards (process-group SIGTERM after fixed window) must be tested with time-shifted fixtures (StartedAt = now-5h) and a live child process group (ForkExec + Setpgid) asserting TERM delivery; otherwise the guard is deletion-green — removing it keeps suites green while breaking README promises and enabling slot/checkout starvation.
