---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T23:54:52Z
identity: test-coverage-20261216T235452-jay-flowers
tier: draft
as_of: "gh-hud@b576462299a79592b6415938f0052d3f2a716730"
---

A shared corpus that runs one case set through two implementations only guards the input classes it enumerates. When one twin centralizes validity (Go's utf8.ValidString gate at the diff level) and the other hand-rolls byte decoding (an awk decoder checking lead-byte ranges plus continuation-byte structure), the classes where the mechanisms differ — surrogates (ED A0-BF), over-range (F4 90-BF), overlongs (E0 80-9F, F0 80-8F), truncations — stay invisible unless each is an explicit corpus row. One both-reject row (a malformed lead byte) makes parity look guarded while whole divergent classes remain untested. Enumerate rows per encoding class where the implementations' rejection mechanisms differ, not just the classes one centralizes, and give divergent rows the fail-closed expected value so the parity test fails until both twins agree.
