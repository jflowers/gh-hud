---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:03:20Z
identity: test-coverage-20261222T200320-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

In gh-hud, a bug fix that reroutes a side effect through a new seam (toolkit CoordOptions.Notify -> hub.ToolkitNotify, PR #710) needs its regression pin at the wiring site (buildToolkit in cmd/gh-hud), not only at the seam's destination: the destination test (TestToolkitNotifyIsAnAlert) stays green when the wiring reverts to notify.OSAScript{}.Notify, exactly re-introducing the bug the PR fixed (rollout notices bypassing hub mute and app alerts). Fifth recurrence of the helper-tested/wiring-deletable pattern (learnings test-coverage-20261217T161008, -20261220T224658, -20261221T133905, -20261222T173621), now at the notification seam. Tell: walk the diff's wiring hunks asking "which check fails if this line reverts?" — for `Notify: notifyFn` the answer was none, because buildToolkit/buildHub have no test home and TestServe's config carries no toolkit manifest. Fix shape: a cmd-layer test that builds the coordinator via buildToolkit with a temp-dir manifest and a recording notifyFn, drives one notify-worthy transition using the fake-Run pattern from internal/toolkit/coord_test.go, and asserts the notice lands as an AlertToolkit; the same test pins the closure's nil-h window (the named return h is nil until hub.New, and only NewCoordinator's never-notify construction keeps startup safe).
