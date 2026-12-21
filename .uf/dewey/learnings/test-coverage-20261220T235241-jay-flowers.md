---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-20T23:52:41Z
identity: test-coverage-20261220T235241-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

In gh-hud (PR #608), a client-side fallback for a state the producer never emits is dead code that hides a producer defect: Mac FleetList.patch and Android FleetList.patch both render "unread: <error>" only when the wire summary is empty and error is non-empty, but the Go producer's Summary() fills "up to date" on the first-read-failure path (the error branch of readPatchState leaves counts at the zero value, so Pending == 0 defeats the -1 unknown sentinels). Both clients' unread tests hand-set the summary-empty state synthetically, so every test home passed while the real first-read-failure state rendered "up to date" — muted in the TUI, warn-tinted but textually "up to date" on Mac/Android. Discipline: when a client adds a fallback for a producer-emitted state, derive the fixture by driving the producer through the real state machine (or assert the producer can emit that state); a fallback for an unreachable state is a smell that the producer's failure path mints a different, unhandled state. Extends learning/test-coverage-20261220T232424 from missing producer branch matrices to client fallbacks that mask them.
