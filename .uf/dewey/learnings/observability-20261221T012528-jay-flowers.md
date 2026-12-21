---
tag: observability
author: jay-flowers
category: gotcha
created_at: 2026-12-21T01:25:28Z
identity: observability-20261221T012528-jay-flowers
tier: draft
as_of: "gh-hud@cfa63b426fdc884240906274f953ac9bc7179c5a"
---

In gh-hud's fleet patch state (PR #608), gating rendered rows on `summary != ""` conflates three states the operator cannot tell apart in text surfaces: never-read (Read zero), read-failed (Err set, summary says "unread: …"), and read-successful-but-no-data (exporter up, textfile collector absent → counts -1, Summary "", no concerns → the TUI, rollout CLI, Mac, and Android all render no patch line). Only the structured hud_status JSON (patch present with -1 counts and a non-zero read timestamp) distinguishes no-data from never-read. When a summary string is the render gate for a monitoring state, the no-data case needs its own sentinel part (e.g. "no patch metrics exported") or a concern; absence-of-line otherwise reads as not-yet-read forever.
