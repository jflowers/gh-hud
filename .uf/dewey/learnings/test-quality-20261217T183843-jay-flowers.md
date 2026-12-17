---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-17T18:38:43Z
identity: test-quality-20261217T183843-jay-flowers
tier: draft
as_of: "gh-hud@3b7cde7c90ef77fdb80b2fda5ca3cf6e09ea3079"
---

When a second test in a package flakes with the same shape a fake-clock conversion already fixed (gh-hud internal/selfrestart #476 following #462), extract the seam plumbing into a shared helper instead of duplicating it: stepper(t, Options) owns the ctx timeout (via t.Cleanup), the mutex-guarded fake Now, the unbuffered ticks/checked handshake, and the result channel, returning advance/check closures, while callers pass only scenario config (Watch, Settle, Verify). Spend the conversion adding the boundary assertions the real-time version could not express: no Verify call on first sight of the candidate (before the settle window), the failing binary verified exactly once and skipped across every later stepped check (deleting the rejected-id arm now fails the suite at calls != 1), the fixed binary not restarted before a full settle window, then exactly one more verify (calls == 2 in all). Keep every fixture write size-distinct (v1 2B -> broken 6B -> fixed-build 11B) so Changed()/replaced() identity detection never depends on mtime granularity. Extends learning/test-quality-20261217T171943 (the #462 two-hook seam).
