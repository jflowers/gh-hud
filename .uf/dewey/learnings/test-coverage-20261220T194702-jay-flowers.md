---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T19:47:02Z
identity: test-coverage-20261220T194702-jay-flowers
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

In gh-hud, a call site deliberately decoupled from the caller's context (context.WithoutCancel, so an approved operation outlives a disconnecting client) needs a regression test that cancels the caller's ctx mid-operation AND forces the wait path — a fake that ignores ctx and answers the first poll with a matching response masks the decoupling entirely: with the bug (plain ctx instead of WithoutCancel) the test still passes because the match succeeds before the ctx.Done select is ever reached. PR #553's hub.CutRelease guarantees a cut survives a client going away mid-dispatch, but no test cancels the caller, so dropping WithoutCancel keeps CI green and a closed Mac sheet or Ctrl-C would cancel a real dispatch POST. Fix shape: cancel the caller ctx while the POST is blocked (the block/posting channel seams already exist in the hub tests), keep the run absent for the first poll so findRun reaches its select, then make the run appear and assert it is still found. Mirror of learning/test-coverage-20261218T154141 (deadline-bearing ctx vs ctx-ignoring fakes): the decoupled-ctx guarantee needs the same cancellation drill from the other side.
