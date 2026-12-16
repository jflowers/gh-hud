---
tag: test-hermeticity
author: jay-flowers
category: pattern
created_at: 2026-12-16T16:32:56Z
identity: test-hermeticity-20261216T163256-jay-flowers
tier: draft
as_of: "gh-hud@c9f20afb5052bc36b6600981ad3f8342c82c4eed"
---

gh-hud resolves the TestTrimOpencodeAuto environmental failure documented in seven learnings (most recently learning/test-environment-20261215T224609-jay-flowers) with the fix those learnings prescribed: a Dispatcher.busyAgents hook field beside ghQuery (nil asks the real herdrAgents — the established per-instance seam pattern, avoiding the package-var mutation the older drainAgents seam uses), a no-agents stub in newTestDispatcher so no dispatch-package test can observe the host's live herdr agents, and a TestTrimOpencodeAuto that injects one fake herdrAgent and asserts the exact two-entry `directory NOT IN ('<busy run>', '<agent cwd>')` list. The strict assertion preserves the exclusion regression lock and newly covers busyDirs's agent-cwd loop, which had zero unit coverage because CI runners have no herdr. Two caveats for future refactors: the exact-substring assertion pins busyDirs's assembly order (run dirs, then agent cwds, then claims), so a behavior-preserving reorder of those loops will fail the test; and the seam's error-degrade branch (hook errors → agents=nil, the condition CI actually runs under) is still untested.
