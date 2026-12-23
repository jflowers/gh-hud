---
tag: go-testing
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:26:39Z
identity: go-testing-20261223T202639-jay-flowers
tier: draft
as_of: "gh-hud@2933fc34fb09fcd627bf5e4976b494aed9988944"
---

A poll loop's context-cancellation branch can be pinned without sleeping or flaky clocks: wrap the API seam so the first poll call cancels the context and returns an error (gh-hud internal/releases/cut_test.go's cancelOnLook around Cut/findRun), run the call under test in a goroutine, and guard the wait with a timeout far below the poll interval — a ctx-ignoring regression then fails in seconds instead of hanging a full poll (1h). Assert the stop directly through the seam's call count, and when the wrapper bypasses the shared fake's REST method it must reproduce the fake's mutex-guarded lazy call counting so the suite stays -race clean.
