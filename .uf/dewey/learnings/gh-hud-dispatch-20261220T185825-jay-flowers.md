---
tag: gh-hud-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-20T18:58:25Z
identity: gh-hud-dispatch-20261220T185825-jay-flowers
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

In gh-hud's dispatcher, epic notes (d.epicNotes) are a one-pass display channel: epicPass drains them on its next call (epics.go), so a note is shown exactly once and then gone. Any best-effort failure an operator might need to see later must also be written somewhere durable — comment-history.json (CommentEvent.AssignErr), a fullsendRun field, or a case — or its only trace vanishes after one dashboard pass.
