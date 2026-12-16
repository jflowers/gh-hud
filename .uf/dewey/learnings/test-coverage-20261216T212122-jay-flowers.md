---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T21:21:22Z
identity: test-coverage-20261216T212122-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
evidence:
  - ".uf/artifacts/dispatch/47b51455-2b1b-4742-ba0b-13f59f4db578.json"
  - "learning/test-quality-20261216T141019"
validity: "current"
---

In gh-hud's dispatcher, a churn predicate wired into several dirty-count call sites needs a pin per changed call site, not one. siblingChurn (internal/dispatch/siblingchurn.go) was filtered at preflight (dirtyLinesForRootWithRestore), refuseDirty (dispatch.go), parseWorkspaces (workspaces.go), and the inspect/overlay-sync/overlays/upkeep scripts, but the tests pinned only preflight, inspect, overlay-sync, and the overlays sweep — a revert of refuseDirty to root-blind dirtyLines(out) or of parseWorkspaces to dirtyLines(porcelain) keeps the suite green while churn-carrying checkouts are silently re-marked dirty on those surfaces. Extension of the call-site pinning pattern (learning test-quality-20261216T141019): when a predicate fans out to N call sites in one change, enumerate the sites from the diff and add a row per site to the mirror test that already exists for that surface (TestUntrackedLearningsAreNotDirty for refuseDirty, checkWorkspace for parseWorkspaces, TestUpkeepDivergedAndCache for upkeepCheckout). Prefer the mirrors' execution-level exact-equality assertions (slices.Equal on Did/Left) over content-level strings.Contains checks: only an executed exact-Did assertion can see a provenance emit condition like upkeepScript's unconditional 'UK did restore sibling churn' echo, which fires whenever the sibling file is dirty — real edits, verification failures, dry runs — whether or not a restore ran.
