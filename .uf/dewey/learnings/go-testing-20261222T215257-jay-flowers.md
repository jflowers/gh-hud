---
tag: go-testing
author: jay-flowers
category: pattern
created_at: 2026-12-22T21:52:57Z
identity: go-testing-20261222T215257-jay-flowers
tier: draft
as_of: "gh-hud@c8529539281709c6cbc787183e8fb54882b61f06"
---

In Go tests that synchronize on a background goroutine by polling a completion flag under a deadline, the flag MUST be asserted after the loop. A poll-then-check-nothing wait makes the deadline bound only the runtime: a close-tail regression that still records the first mutation passes after a slow stall instead of failing. gh-hud's internal/dispatch wrap-up tests establish the full shape — TestWrapUpEpic_ClosesReleasePiece polls Released then t.Fatal("never marked released") plus slices.Equal on the complete mutation log, and TestWrapUpEpic_CloseRetryDoesNotCommentAgain's pass() helper ends its closingPiece deadline with t.Fatal("the close never finished") — and PR #726's TestWrapUpEpic_ClosePassReadsSnapshotOnce shows the gap: it copies the poll but asserts only got[0], so the deadline can expire into a pass. Extends learning go-testing-20261222T201023 from the marker-emptiness poll to the general rule: assert the outcome you polled for, and compare the full mutation sequence, not its first element.
