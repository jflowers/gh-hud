---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T16:50:14Z
identity: test-coverage-20261221T165014-jay-flowers
tier: draft
as_of: "gh-hud@39fce3507344cb9a1fbcd213c040a025d66f93f9"
---

A fake that discards a parameter makes the caller's mapping of that parameter unpinned. In gh-hud PR #553, internal/hub's fakeDisp.SnoozeRelease(repo, _ time.Duration, _) drops the duration, so TestSnoozeRelease_Days passes while hub/release.go's days→duration conversion (and SnoozeReleaseResponse.Until/Latest on the wire) could drop its *24 with no failing check — a 7-day snooze would hold for 7 hours, green CI. The repo's exact-argv pinning discipline (cut_test.go asserting f.posts[0] against the exact dispatch payload) must extend to conversion seams: a fake standing between a unit and its caller should record the mapped value it received (the duration, not the days), and the test should assert it. Review tell: grep test fakes for blank-underscore parameters whose values the layer under test computes; each one is an unobserved mapping. Extends learning/test-coverage-20261216T142607's 'stub that ignores the request' tell from wire calls to layer-conversion seams.
