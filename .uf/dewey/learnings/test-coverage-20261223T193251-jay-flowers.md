---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:32:51Z
identity: test-coverage-20261223T193251-jay-flowers
tier: draft
as_of: "gh-hud@1fb37f5c06b051982c0e9cefaf7e4755b08d379d"
---

In gh-hud's mac target, a check harness that imports only GHHudKit (GHHudChecks) cannot fail when app-target wiring reverts: PR #771's `conn.cutRelease(..., head: p.sha)` and `model.cleanupError = r.cleanupError` live in macos/Sources/GHHud/CutReleaseSheet.swift, one import boundary away from every check, so reverting the sheet to cut p.head (HEAD instead of the approved older commit) or dropping the cleanup caption keeps `swift run GHHudChecks` at 452/452. The Kit layer was pinned well (CutPlan.sha, canCut killing rows, summary suffix), which makes the gap easy to miss — the checks pass because they cover a different layer than the one that changed. Fix shape: keep load-bearing decisions in the layer the harness imports (a CutPlan property or response-handling helper in GHHudKit), or extend the harness to the app target; and when a coverage map row claims a sheet is covered by a Kit-only harness, name the wiring that is not.
