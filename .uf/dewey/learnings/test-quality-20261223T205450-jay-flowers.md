---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:54:50Z
identity: test-quality-20261223T205450-jay-flowers
tier: draft
as_of: "gh-hud@3d3fa8a1de5e7f33c942add51740d432f29341a3"
---

Helper-tested/wiring-deletable anti-pattern: moving the drain-then-close sequence into internal/dispatch as a single tested method (e.g., CloseAndDrain reporting leftovers through d.logf) lets the existing gated-launch fixture (deadline expires → Close releases lock → second New owns it → late save skipped by owner check) pin the wiring directly; cmd/gh-hud stays a one-line wrapper, eliminating the cross-package deletion-green gap seen in close_test.go:11 vs quit_test.go.
