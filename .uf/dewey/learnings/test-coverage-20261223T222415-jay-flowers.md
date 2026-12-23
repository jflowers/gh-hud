---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-23T22:24:15Z
identity: test-coverage-20261223T222415-jay-flowers
tier: draft
as_of: "gh-hud@5e03ed331e03629eb8f8947b9da0afe5f937dac9"
---

A legacy-compatibility test that exercises only the case where old and new behavior coincide pins nothing about the change. In gh-hud PR #771, the only test for the new no-sha Cut fallback (TestCutRelease_LegacyHead) drove a green HEAD whose fake commits had no parents — a fixture where the new first-parent walk-back could never fire — while the walk-back (TestNewPlan_WalksBackToGreen) and the release-branch dispatch (TestCut_OlderCommitFromAReleaseBranch) were each pinned only with explicit inputs; the unpinned intersection was a legacy client's irreversible release of a green ancestor it never approved, exactly the composition where the PR body and the code disagreed. When a PR changes a fallback on an irreversible operation, the first test to write is the composition where the new behavior diverges from what existing clients were promised: a fixture with the full ancestor history, and assertions on the released SHA, the dispatch ref, and the write sequence — err==nil plus a POST count cannot fail when the wrong commit ships.
