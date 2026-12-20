---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-20T22:46:56Z
identity: test-coverage-20261220T224656-jay-flowers
tier: draft
as_of: "gh-hud@ef25dffa79e3f2c8a95b656e1dd3a49696bca42d"
---

In gh-hud's fleet package, a struct whose "unknown" sentinel (PatchState.Pending = -1) is set only by the parse constructor (patchStateOf) and not by the zero value lets the failure path read as known-good: a machine whose first read fails keeps zero-value Pending 0, so Summary() reports "up to date" for a permanently unreadable machine while the suite stays green, because the failure-path test covers only failure-after-success. Tell: the client check suites (GHHudChecks, DeweyTest) pin the intended string ("unread: <error>") for a scenario the server's own code cannot produce — when a client check pins a scenario string, pin the same scenario server-side, and always test the never-successfully-read machine's failure, not just the previously-read one's.
