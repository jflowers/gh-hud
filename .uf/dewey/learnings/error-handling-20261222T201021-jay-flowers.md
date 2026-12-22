---
tag: error-handling
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:10:21Z
identity: error-handling-20261222T201021-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

In a retried comment-then-close flow against an external system, a persisted per-step done flag (gh-hud's epic.Release.Commented, issues #633/#711) makes sequential retries skip the unguarded write — but two disciplines keep the flag trustworthy: persist it immediately after the unguarded write succeeds, not after the whole flow returns (a crash in the window reverts the flag and re-fires the write once), and record it on every terminal path (a success branch that drops the return value persists released=true with commented=false, under-recording an effect that landed). An in-flight marker map (closingPiece) only dedupes concurrent attempts, never sequential retries, and persists nothing across restarts.
