---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T23:35:51Z
identity: test-coverage-20261220T233551-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

In gh-hud PR #608's patch-state tests, a metrics fixture that only feeds patchStateOf/Summary created the appearance of threshold coverage: macMetrics carried MacOS=1 but never reached the concern path, and workerMetrics' fleet_patch_versionlock_entries 0 left the held arm off, so 2 of 4 vmalert-parity thresholds (macOS 7d, held 7d) had zero execution through readPatchStates — while the consumer tests (convert/mcp) hand-built their Concerns strings and pinned only the wire/render, not the generator. When a feature's contract is 'N thresholds matching an external rule set', each arm needs a fixture driven through the full concern path: past its threshold with an exact-string assertion, across a persisted-patch_since restart harness, and cleared when the metric drops; plus a just-under-threshold read asserting absence, because presence-only pairs of reads bound a threshold only from above (a 7d→4d regression survives, and in-range threshold mutants stay green). The fakeRunner.metricsOut + injectable-clock + shared-t.TempDir restart harness makes each arm cheap to add; no new harness is needed.
