---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T21:50:16Z
identity: test-coverage-20261220T215016-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud's dispatcher, a background watcher sweep wired into updateTrain (PR #577's closeReleasedPiecesLocked, closing a wrap-up epic's release piece once the Releases snapshot lands the tag) needs at least one test that drives the close through updateTrain itself with the watched state armed — flip the snapshot to the released tag, then run the pass. TestWrapUpEpic_ClosesReleasePiece called the locked helper directly (its updateTrain calls ran only before the tag landed and after Released was set), so deleting the wiring line in updateTrain kept the suite green while the piece never auto-closed. Extends the AutoDispatch wiring rule (learnings test-coverage-20261214T195248, test-coverage-20261217T161008) from pass-level reads to pass-spawned background closes: the tell is the same — a test whose pass-level calls can never reach the armed state, plus direct calls to the helper that carry all the assertions. The dedup (closingPiece) can still be pinned by invoking the pass twice before the first close finishes.
