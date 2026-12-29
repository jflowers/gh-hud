---
tag: error-handling
author: jay-flowers
category: gotcha
created_at: 2026-12-29T19:39:38Z
identity: error-handling-20261229T193938-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
evidence:
  - ".uf/artifacts/dispatch/0a5b117e-3ab7-45ff-a1fa-28bf8bba29f7.json"
  - "internal/dispatch/epics.go"
  - "cmd/gh-hud/epic.go"
---

When a change widens what a persisted state means, audit every refusal message keyed to that state. In gh-hud's epic-outcome change (opsx/track-an-epic-to-its-outcome-not-just-it, issue #1036), Epic.Complete went from "every piece done" to "every piece done AND the outcome holding" (NoteOutcomeWait keeps Complete nil while a finished epic waits on a release or rollout), and the unchanged finish refusals — the hub's FinishEpic guard and the CLI epicFinish pre-check — still claim "every piece of its approved plan must be done or dropped", which is false for a waiting epic whose pieces are all done; the message points the owner at the wrong remedy while the true reason (WaitsOn) sits available on both sides. Rule of thumb: when a guard condition gains a new way to trip, grep every consumer of that condition and split the message per cause.
