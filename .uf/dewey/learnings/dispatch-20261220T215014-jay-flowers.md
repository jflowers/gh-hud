---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-20T21:50:14Z
identity: dispatch-20261220T215014-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud's internal/dispatch, an owner-triggered flow that creates issues on GitHub cannot be guarded by scanning d.epics under d.mu and then releasing the lock before the network I/O: that check-then-act window lets both a retry after a partial failure and two overlapping calls pass the guard and open duplicate issues in the user's name (WrapUpRelease's one-open-wrap-up-epic guard in release_wrapup.go is the example). Guard such flows with an in-flight marker held for the duration of the operation, and make retries safe by detecting the partially-created state (e.g., an existing open issue with the generated title) before writing again — mirroring CutRelease's one-cut-at-a-time-per-repo pattern.
