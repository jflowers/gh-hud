---
tag: state-management
author: jay-flowers
category: gotcha
created_at: 2026-12-29T17:17:06Z
identity: state-management-20261229T171706-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
---

In gh-hud, a diagnostic wait message pinned to one state must be produced only by that state's branch. outcomeWait's `!watched || rel.ReleasedAt.IsZero()` handed two distinct unknowns — a repo the releases watcher doesn't cover, and a covered repo whose latest release can't be judged (never released, or the fetch errored, both of which leave ReleasedAt zero while the repo stays in the snapshot) — to one message, "(the releases watcher isn't watching it)". A watched, never-released repo is the steady state of an epic waiting on a repo's first release, so the wait displays a false cause whose README remedy (add the repo to the manifest) cannot clear it. Extends the three-valued unknown discipline (learning/state-management-20261229T153817): beyond covered / not-covered / unread, a snapshot entry with no answer yet is its own leg and needs its own words.
