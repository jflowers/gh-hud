---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T01:35:50Z
identity: test-coverage-20261220T013550-jay-flowers
tier: draft
as_of: "gh-hud@37933207ef9e964b881bef7adefcac4c59396a51"
---

In gh-hud's fleet package, a new rollout State added to a consumer switch is deletable with the whole suite green unless every established per-state test home gains a row for it in the same PR. PR #530's StatePatching flowed through Busy() (fleet.go:677), SetMachines (:637), passRefusalLocked (deweypass.go:201), planLocked (:357), syncDrainLocked (:704), Snapshot's Active switch (:867), the ui fleetStateGlyph and ansible-note render (view.go), and the rollout view note (rollout.go) — but only the api round-trip home (TestFleetAnsibleNoteRoundTrip, convert_test.go:265) gained its row; TestBusyWhileApplying's []State loop, TestSetMachinesKeepsAMachineMidStep, TestDeweyPassRefusalsAndCancel's refusal assertion, internal/ui/fleet_test.go's machine rows, and cmd/gh-hud/rollout_test.go's fakeHub still enumerate only the sibling states. The new feature's own flow tests never observe the transient patching state, because the fake runner drives drain→patch→apply synchronously inside one poll. Discipline: after adding a state to a switch, grep each touched package's tests for the sibling states (StateApplying, StateVerifying) and extend every loop, case, and rendered-string assertion that enumerates them. The consumer switches are the rollout's safety interlocks (hub-restart guard, membership guard, Dewey-pass guard), and CI enforces no coverage threshold, so an untested arm is a silent operational hole.
