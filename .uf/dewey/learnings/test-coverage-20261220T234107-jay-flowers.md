---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T23:41:07Z
identity: test-coverage-20261220T234107-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

In gh-hud's internal/fleet (PR #608), a feature whose production entry point is a long-running loop method is left unguarded by helper-level tests: patchstate_test.go drove readPatchStates directly and synchronously, so Coordinator.Run's new wiring — the pre-loop readPatches() pass, the patchBusy single-flight guard, the spawned read goroutine, and the patchT.C select arm — was deletable (or degradable to a blocking synchronous read that reintroduces the stall the wiring exists to prevent) with the whole suite green, and the new goroutine-vs-Snapshot interleaving never ran under -race. Discipline: when a change wires a helper into a loop, goroutine, or channel, add at least one test that drives the production entry point — start Run in a goroutine with a cancellable context, poll the public Snapshot on a bounded deadline until the helper's effect appears, assert specific values, then cancel and wait — so -race covers the real interleaving. Wall-clock time.NewTicker arms additionally need an injected interval (an Options field defaulting to the const) to be drivable at all; a const-bound 15-minute ticker leaves its select arm permanently untestable, unlike a config-bound pollEvery. Extends learning/test-coverage-20261217T161008 (helper tested, call-site wiring deletable) from dispatch to fleet loop wiring.
