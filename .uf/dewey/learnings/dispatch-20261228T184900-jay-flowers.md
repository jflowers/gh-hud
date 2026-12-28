---
tag: dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-28T18:49:00Z
identity: dispatch-20261228T184900-jay-flowers
tier: draft
as_of: "gh-hud@bd9e4be81de218444ffe9c98f10350af991da4ed"
evidence:
  - "internal/dispatch/lean.go"
  - "internal/dispatch/cancel.go"
  - "internal/dispatch/lean_reap_kill_test.go"
---

Local lean runs that trap SIGTERM (wrapper `trap '' TERM`) outlive both CancelRun and lean_max_run cap unless the reaper escalates TERM → grace (15s leanKillGrace) → KILL. Fix pattern: cancelRun records leanTermed time via noteLeanTermLocked, reaper routes local runs through leanLocalStopLocked/leanStopLocked bookkeeping and sends SIGKILL once grace expires; a hub restart resumes grace from its first pass. Regression tests use a TERM-immune fake claude (trap '' TERM + FIFO sync) driven by a now seam (no sleeps) plus end-to-end FIFO-synchronized integration tests guarded with testing.Short().
