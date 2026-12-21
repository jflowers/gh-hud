---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:39:05Z
identity: test-coverage-20261221T133905-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

In gh-hud's internal/dispatch, a new dispatch-path function sitting behind two upstream validation gates (canQueue's leanFor check and taskCommand's) keeps every one of its own early-return guards deletion-green: the gates refuse failure configurations before dispatchCore, so the function's arms never run under test even when the shared validator is queue-tested with shallow err==nil-only assertions. The Record the function seeds is equally unpinned where its consumers are destructive: Record.PID and the Setpgid wiring are the negative-pgid kill targets of CancelRun (cancel.go:104, syscall.Kill(-rec.PID, SIGTERM)) and reapLeanLocked's max-run SIGTERM, and a pgid/kill regression surfaces only as a swallowed ESRCH followed by a 30-second waitRun timeout — never a crisp assertion; Title can be deleted outright with the suite green. Discipline: for each new gated dispatch function, drive its DispatchIn entry past the gates with one failure configuration per guard (missing PATH binary via t.Setenv, StateDir/logs as a regular file for the O_EXCL open, nonexistent cmd.Dir for Start failure), asserting the specific wrapped error string and that d.snapshot() stays empty (the error-return-before-record contract); and pin the seeded Record directly in the success test — PID > 0 with pgid != the test's own (syscall.Getpgrp), rec.Log exists with 0o600 under StateDir/logs, Title equals taskCommand's title — instead of deferring to downstream consumers whose failure mode is a timeout. Extends learning/test-coverage-20261217T161008 (helper tested, call-site wiring deletable) from slot coordination to gated dispatch functions with destructive record contracts.
