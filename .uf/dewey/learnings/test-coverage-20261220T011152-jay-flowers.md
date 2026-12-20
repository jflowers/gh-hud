---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T01:11:52Z
identity: test-coverage-20261220T011152-jay-flowers
tier: draft
as_of: "gh-hud@9d32649206b3f3c55406ac49d312d2ea3f059222"
---

In gh-hud's internal/fleet, threading a new rollout State value (PR #530's StatePatching) is a sweep across consumer-switch test homes, not just the core-path tests: Busy (TestBusyWhileApplying's state loop), SetMachines (TestSetMachinesKeepsAMachineMidStep), Dewey-pass refusals (TestDeweyPassRefusalsAndCancel), pin-only DrainWhy/NoDrain (TestPinOnlyStateAndDrainWhy), and every client surface (internal/ui/fleet_test.go's per-machine note-line tests, cmd/gh-hud/rollout_test.go's fake snapshot). PR #530's new ansible_test.go pins the rollout path well — call order, hub flag, FAIL pause, restart persistence — but left all of those homes at their pre-PR shape, so mutants dropping StatePatching from Busy (restart allowed mid-ansible), SetMachines (mid-patch machine silently removed), or the pass refusal (Dewey pass mid-patch) keep the suite green. Extends the RunStatus threading rule (learning/test-coverage-20261216T140705) from dispatch statuses to fleet State values: enumerate the switches the new value touches and extend each one's established home before declaring the threading done.
