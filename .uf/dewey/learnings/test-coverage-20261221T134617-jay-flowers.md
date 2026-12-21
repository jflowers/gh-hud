---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:46:17Z
identity: test-coverage-20261221T134617-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

In gh-hud's internal/dispatch, a time-based supervision bound whose only trigger is a record's age (leanMaxRun = 4h behind reapLeanLocked's group TERM at lean.go:269, surfaced to users by readLean's "stopped after 4h" override at lean.go:435) is deletion-green whenever every fixture seeds StartedAt: time.Now() — the suite passes with the kill and the override deleted, while the README's "One that takes over 4 hours is stopped" promise and the run's only bound silently vanish. The branches are cheaply drivable with the file's own seams: reapLeanLocked receives `now` from observeAgents, so a test ForkExecs a live child (Setpgid, TERM trap writing a file), seeds d.records with StartedAt five hours old and no .exit file, drives observeAgents(nil) like TestLean_FinishedAfterHubRestart, and asserts the trap file exists plus FailReason "stopped after 4h0m0s"; the readLean override additionally needs one table row with exit nil/143 and an aged StartedAt; a fail-closed parse guard (parseLeanResult's "run-result: line doesn't parse") likewise needs one judgeLean row whose run-result body is malformed JSON. Extends the helper-tested/wiring-untested family (test-coverage-20261217T161008, test-coverage-20261221T133905) from call-site wiring to age-triggered supervision: the tell is a `now.Sub(r.StartedAt) > const` guard with no fixture older than the const.
