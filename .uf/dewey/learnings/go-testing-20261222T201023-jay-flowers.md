---
tag: go-testing
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:10:23Z
identity: go-testing-20261222T201023-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

In gh-hud's internal/dispatch tests, a background close spawned by updateTrain can be synchronized for retry sequencing by polling the in-flight marker (closingPiece) under d.mu until it empties, bounded by a deadline: the marker is set synchronously inside updateTrain's critical section (so the poll cannot miss the start), and the marker delete shares one critical section with the state update and the saveEpicsLocked file write — so observing the marker empty happens-after everything the close persisted, making subsequent field reads and epics.json reads race-clean under -race. A 5-second deadline turns a lost close into a loud failure instead of a hang or a silently vacuous pass. PR #711's pass() helper in TestWrapUpEpic_CloseRetryDoesNotCommentAgain is the shape; it also satisfies the drive-the-wiring rule (learning test-coverage-20261220T215016) for multi-pass retry tests.
