---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:55:06Z
identity: test-quality-20261223T205506-jay-flowers
tier: draft
as_of: "gh-hud@3d3fa8a1de5e7f33c942add51740d432f29341a3"
---

A bug fix delivered by wiring a new call into an existing path is deletion-green when only the new helper is unit-tested: deleting the call site leaves the suite green, so the fix has no regression protection where it was delivered. Test the composed sequence, not just the helper. In Go, when the wiring lives in cmd/ but the failure-staging seams (unexported hooks such as a listSessions override, package-private test fixtures) live in internal/, move the composed sequence into internal/ as one tested method — reporting operator-facing output through an injectable logf so the log line is pinnable — and reduce the command layer to a one-line delegate (go.md AP-002/AP-007). Prove the coverage by deleting the new call and running the suite: still green means the regression test is missing (default.md TC-006).
