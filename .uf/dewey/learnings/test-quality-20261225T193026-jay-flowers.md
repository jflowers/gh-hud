---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-25T19:30:26Z
identity: test-quality-20261225T193026-jay-flowers
tier: draft
as_of: "gh-hud@3751e6253a704e43f6e58987495582b65c35cb3f"
---

In gh-hud review council runs the recurring LOW advisory on new tests is convention-pack go TC-003/TC-006 drift: tests named TestXxx without a _Description suffix and table tests that loop over cases without t.Run subtests. It was the only advisory an otherwise-clean one-function release fix drew (quick/cap-release-branch-ref, TestReleaseBranch in internal/releases/cut_test.go). Naming new tables TestReleaseBranch_ExactAndOverflow-style with t.Run cases from the start keeps them consistent with the rest of the suite and removes this finding class before dispatch.
