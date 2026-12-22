---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T17:36:21Z
identity: test-coverage-20261222T173621-jay-flowers
tier: draft
as_of: "gh-hud@cc335fe6042ca6845ae97b927d5c15469686db0a"
---

In gh-hud, a feature flag derived at the cmd-layer config boundary (dispatchOptionsWith setting Options.NoHubSlots from cfg.MaxConcurrent == 0) is deletable with a green suite when every downstream test hand-sets the flag or hand-builds its consequence (Machine{Max: 0} via localM(0)): normalizeOptions re-clamps MaxConcurrent back to the default 2 at startup (dispatch.New) and on every reload (SetOptions reached from hub.ApplyConfig via h.opts.DispatchOptions), so deleting the deriving line silently reverts the hub to dispatching instead of failing loudly. Fourth recurrence of the helper-tested/wiring-deletable pattern, extending learnings test-coverage-20261217T161008, -20261220T224658, and -20261221T133905 from internal helper call sites to derived cmd-boundary flags. Discipline: pin each derived boundary flag with a test on the deriving function (extend the dispatchOptions tests in cmd/gh-hud/labels_test.go), pin the Options-to-Machine glue at the Dispatcher level (New -> localMachine().Max), drive the refusal through DispatchIn like TestDispatchIn_RefusesWhenStartsFillSlots, and pin the reload leg through hub.ApplyConfig with the fake dispatcher's recorded SetOptions options — reload re-enters normalizeOptions, where the silent default lives.
