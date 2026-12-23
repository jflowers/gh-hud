---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T18:50:53Z
identity: test-coverage-20261223T185053-jay-flowers
tier: draft
as_of: "gh-hud@5687b3f3f2215169f13d84e45548c7cc3da6fa54"
---

In gh-hud's internal/dispatch, a liveness predicate with multiple consumers that act in opposite directions (recordLive/tuiPhaseOf feed both slotFree, which refuses admission when live, and observeAgents, which finishes the run when not live) needs each behavior-changing branch pinned through each consumer, not just one. The #463 registration-lag fix (PR branch fix/slot-registration-lag) pinned slot admission (TestSlotFree_CountsRegisteringAgents) and the dispatchCore ordering (TestDispatchIn_CountsStartRecordedDuringAgentList, whose stalling fake-herdr script is the seam that holds one start inside preflight while a second checks), but the TUI reaping leg — a fresh unlisted TUI record must not be handed to finishRecord during registerGrace — has no observeAgents test, and TestTUIPhase's table gained no row for the new branch. A regression in the reaping path kills runs at birth while every admission test stays green. Extends the call-site wiring rule (learning/test-coverage-20261217T161008) from one production call site to every consumer that acts differently on the same predicate.
