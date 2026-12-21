---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T15:27:43Z
identity: test-coverage-20261221T152743-jay-flowers
tier: draft
as_of: "gh-hud@61e58e08086e438df30dd6f149ae04c617e84f3d"
---

In gh-hud's dispatch tests, synchronizing a child process's signal-trap installation with a fixed sleep races process startup under `-race -shuffle=on` with parallel packages: PR #657's TestLean_StopsRunsPastFourHours slept 200ms between syscall.ForkExec and the observeAgents pass whose reapLeanLocked TERMs the group, so a loaded runner can kill sh before its trap arms and the failure reads 'the child never saw the TERM' — misattributing a test race to the production reap logic. The durable pattern sits in the same file's TestLean_CancelWaitsForAgent: the child arms its trap, then writes a readiness file, and the test polls for that file with a deadline before sending the signal. Arm-then-signal with an observable readiness file, never sleep-then-hope.
