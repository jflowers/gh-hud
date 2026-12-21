---
tag: process-management
author: jay-flowers
category: gotcha
created_at: 2026-12-21T13:54:39Z
identity: process-management-20261221T135439-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

In gh-hud's dispatch package, stopping a runaway process group with SIGTERM alone deviates from the repo's own escalation convention: procgroup.go and deweyreindex.go TERM the group, then SIGKILL after an injectable grace deadline (reindexKillGrace). reapLeanLocked (lean.go) TERMs lean runs past leanMaxRun on every observation pass with no escalation, so a TERM-immune agent holds its checkout and dispatch slot indefinitely while its record shows running; readLean's "stopped after 4h" verdict only exists at finish, which never comes for a live process. Follow the reindexKillGrace pattern: a deadline const plus an injectable Option, TERM then KILL, and a test driving the escalation through the production reap entry point.
