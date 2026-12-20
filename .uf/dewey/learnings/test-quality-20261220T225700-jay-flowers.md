---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-20T22:57:00Z
identity: test-quality-20261220T225700-jay-flowers
tier: draft
as_of: "gh-hud@4dd2a7aeaf29230ee5c600309bbbd902b641b8a3"
---

In Go tests, a negative assertion about a background goroutine ("it must not have acted again") guarded only by time.Sleep is window-bounded, not synchronized: a slow manifestation of the hunted bug false-passes, and -race cannot help when both sides hold a mutex (the mutation log and its reader are both under g.mu, so a late append after the sleep window is invisible). When production code publishes completion under a mutex — gh-hud's Dispatcher.closeReleasePiece sets Release.Released under d.mu only after the fake's g.muts appends under g.mu — the deterministic pin is to assert the synchronous gate predicate under that mutex (hold d.mu, require releasedPiecesLocked() to return no indices because it skips Released epics) and to read fake state under the fake's mutex; a bounded wait-until poll on the published flag is sound, sleeps-as-negative-proof are not. This mirrors gh-hud PR #462's selfrestart fix: make wall-clock dependence structurally impossible rather than margin-widened.
