---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-20T01:42:48Z
identity: test-quality-20261220T014248-jay-flowers
tier: draft
as_of: "gh-hud@37933207ef9e964b881bef7adefcac4c59396a51"
---

When a fake test double records each command family in its own slice, cross-command ordering goes unpinned: an exact-sequence assertion on one slice plus a count-only assertion on the other keeps reordering mutants green on the success path. gh-hud PR #530's fleet tests hit this — the success test verified the exact ansibleCalls sequence and a bare len(applyCalls) == 3, so an apply-before-patch mutant survived every success assertion; only the failure test's applyCalls-empty check caught a global flip, incidentally. When the contract under test is "A happens before B" per entity, record all order-relevant invocations in one interleaved slice (or stamp entries with a sequence number) and assert the full expected sequence. A test named for an ordering property (…BeforeEachApply) must assert that property — and because a synchronous fake drives the flow deterministically inside one poll, the full interleaved sequence is always available to assert.
