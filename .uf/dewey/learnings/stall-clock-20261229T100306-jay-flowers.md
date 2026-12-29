---
tag: stall-clock
author: jay-flowers
category: pattern
created_at: 2026-12-29T10:03:06Z
identity: stall-clock-20261229T100306-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
---

An escalation clock keyed to a wait must stamp once per wait episode, never per change of the wait's rendered text. In gh-hud's epic-outcome wait, rollout stage churn (proposed → running → failed) rewrites WaitsOn on every status pass; an implementation that re-stamps WaitingSince whenever the text changes lets a wedged rollout reset the 72h epic_stall clock forever, so the case never fires for exactly the waits it exists to escalate. Key the stamp to the wait's existence (first non-empty after a clear), not its wording, and pin that in the normative delta — not only in design prose.
