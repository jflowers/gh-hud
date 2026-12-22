---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T21:41:43Z
identity: test-coverage-20261222T214143-jay-flowers
tier: draft
as_of: "gh-hud@80d8514d752e15407df104ddd944d5306d40b1fc"
---

In gh-hud's internal/dispatch, a data-writing A/B gate in dispatchCore (ripwire trial, PR #715) repeats the helper-tested/wiring-untested pattern with a harsher failure mode: unlike the refusal guards before it (slotFree PR #455, prepareRules PR #396, leanReady PR #657), a broken trial gate fails silently — dispatches run with arm "" outside the trial, so the fleet A/B dataset the gate exists to produce (#626) is quietly invalid with zero failing tests. Detection signals for this class: a hook field commented "A hook for tests" that no test assigns (d.prepareRipwire, dispatch.go:582); a feature's Options struct enabled by exactly one unit-test helper that never reaches the gate; and an empty-struct round-trip test guarding newly added wire fields (convert_test.go:212 round-trips dispatch.Run{} and cannot see RunToPB dropping Arm). The documented fix chain extends from the prior learnings: a recording stub on the hook asserts armed-only calls; an error-injecting stub asserts the dispatch refuses before any launch; a success test pins Arm/Ripwire/LegendSeen on the returned Record and d.Runs(); and a populated round-trip (the TestDispatchRecordKeepsPlacement pattern) pins the wire mapping and the runOf view mapping.
