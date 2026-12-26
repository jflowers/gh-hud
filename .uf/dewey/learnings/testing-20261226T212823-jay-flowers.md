---
tag: testing
author: jay-flowers
category: decision
created_at: 2026-12-26T21:28:23Z
identity: testing-20261226T212823-jay-flowers
tier: draft
as_of: "gh-hud@fc053606b35cf115837dafa2ab0f765748de239a"
evidence:
  - "internal/dispatch/lean_test.go:290"
  - "internal/dispatch/lean_remote_test.go:560"
---

Deadline-bounded file-existence polling (20ms interval, 10s deadline, poll-until-observed) is the established idiom for waiting on foreign-process readiness in gh-hud internal/dispatch tests — e.g. waiting for a spawned sh to install its TERM trap — because an external ForkExec child exposes no channel to synchronize on. The review council accepted new uses of the inherited pattern (TestCancelRun_SignalsLocalRunsRegardlessOfIdentity readiness polls) as advisory-only divergence from the channels-not-polls rule; new in-process synchronization must still use channels, and readiness markers should make the wait deterministic rather than fixed-delay-then-assert.
