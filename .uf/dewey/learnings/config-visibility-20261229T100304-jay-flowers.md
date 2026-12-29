---
tag: config-visibility
author: jay-flowers
category: gotcha
created_at: 2026-12-29T10:03:04Z
identity: config-visibility-20261229T100304-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
---

In gh-hud, a duration knob that silently falls back to the default when its value fails to parse (OutcomeStallEvery mirrors the fleet-poll fallback) is write-only from the operator's seat: no load error, no log line, no reload notice — outcome_stall = "48" reads as set but behaves as 72h. The repo's [dispatch] duration knobs (decodeDispatchScalar, lean_max_run #682) show the loud pattern: reject bad values with an error naming the key, and emit a diff.go reload notice. New duration knobs on an unattended hub should at least log a warning when a non-empty configured value is discarded.
