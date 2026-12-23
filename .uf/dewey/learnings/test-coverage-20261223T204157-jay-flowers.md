---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:41:57Z
identity: test-coverage-20261223T204157-jay-flowers
tier: draft
as_of: "gh-hud@0fa1e0b48245801d0f732f763f18d6011c4528db"
---

In gh-hud, a fix whose last mile is a quit/cleanup wrapper in package main (PR #772's closeDispatch: Drain, log leftovers, Close) is deletion-green when the helper is exhaustively unit-tested in internal/dispatch but the wrapper's own package cannot reach the seams (the unexported listSessions hook) needed to stage the one scenario the fix exists for. The suite pins the mechanism — Drain's deadline/wait/refusal paths and the closing guard, which TestClose_NeverTakesTheLockBack exercises for real because owns() re-acquires through acquireOwnership — while the single call site that constitutes the fix can be reverted with CI green: on the nothing-launching path closeDispatch is behaviorally identical to Close, so TestCloseDispatch_ReleasesTheLock passes with Drain deleted. Latest recurrence of the helper-tested/wiring-deletable family (learnings test-coverage-20261220T215016, -20261221T130258, -20261222T173621, -20261222T214143), now crossing a package boundary. Discipline: when a fix's entry point must live in cmd/, move the sequence into the package that owns the seams as one tested method (drain-then-close reporting leftovers through d.logf) and leave main a one-line call; the quit scenario (gated launch → drain deadline → Close → next New owns the lock → straggler's late save skipped by saveStateLocked's owner check) is only constructible there.
