---
tag: logging
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:02:57Z
identity: logging-20261221T130257-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

A `--verbose --output-format stream-json` agent log is the largest artifact a dispatch produces (every event and tool result of a multi-hour frontier-model run), and a finish-time judge that os.ReadFile's the whole log turns that size into a memory spike. Pair a new high-fidelity log type with a retention policy and bounded reads from day one — the repo already has the pattern (pruneLogs keeping the newest N for supervisor runs, maxLogs in the toolkit).
