---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T23:16:49Z
identity: test-coverage-20261216T231649-jay-flowers
tier: draft
as_of: "gh-hud@616a46500b726601d96ade4926bd8747ef708d1f"
---

When a Go predicate and its awk/shell twin must agree by design, a shared parity corpus is only as strong as its enumeration of byte-encoding classes: the twins reject invalid UTF-8 through different mechanisms (Go centralizes validity in utf8.ValidString; the awk twin hand-rolls a byte decoder that validates continuation-byte structure only), so one truncated-sequence fixture makes parity look guarded while surrogate-encoded (ED A0-BF) and above-U+10FFFF (F4 90-BF) scalars — which decode cleanly in the hand-rolled decoder — diverge silently between the twins, fail-open on the shell side. Enumerate 2/3/4-byte, truncated, surrogate, and over-range cases in the shared corpus, not just the classes one implementation happens to reject centrally. Extends learning/test-coverage-20261215T141817-jay-flowers: a double that agrees for the wrong reason is the same gap as a stub that ignores the request.
