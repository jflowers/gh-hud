---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:48:13Z
identity: test-coverage-20261223T204813-jay-flowers
tier: draft
as_of: "gh-hud@58faf5853b817111dd7c0a147a9d06be80ad9079"
---

In gh-hud's internal/dispatch, the default-branch-rename helper (followRenameFn, PR #775) is embedded in two consumers — preflight and upkeep — but its tests only ever rename the branch the checkout is sitting on: git branch -m on the *current* branch. Upkeep's bread-and-butter state, a checkout parked on a side branch with its local default ref still named main, drives git branch -m on a *non-current* branch plus the move-ref-not-checked-out flow — an intersection of two independently tested flows (TestUpkeepBranches "work on it" pins move-with-side-work without a rename; the rename subtests pin rename-with-work-on-the-default-branch) that no single test pins, so a regression in the non-current rename path keeps every test green. When new shell logic is embedded in multiple consumers, cross it with each consumer's realistic checkout states, not just the state the fixing scenario happened to be in — extends the per-consumer sweep rule (learning/test-coverage-20261223T185053).
