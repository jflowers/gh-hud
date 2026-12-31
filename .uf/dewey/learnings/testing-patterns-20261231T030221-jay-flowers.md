---
tag: testing-patterns
author: jay-flowers
category: gotcha
created_at: 2026-12-31T03:02:21Z
identity: testing-patterns-20261231T030221-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/4cd00d12-77b3-4030-ae53-f1c5f6fa3619.json"
  - "internal/dispatch/v2probe.go"
  - "internal/dispatch/v2traversal_test.go"
---

filepath.Join lexically resolves '..' segments (its result is Cleaned), so building a traversal-escape fixture path with Join hands the system under test the pre-resolved target — the escape never happens. In gh-hud's v2 confinement live tests, filepath.Join(root, sc.name, "work", "..", "..", "..", "..", "etc", "hosts") collapsed to /etc/hosts before the pinned v2 binary's permission layer saw any input, so the 'traversal' scenarios silently re-tested a direct external read while README, CHANGELOG, and FR-001 claimed the '..' class was proven against the live binary. Build escape paths with raw string concatenation so the dots survive to the permission layer, and pin the emitted path shape in a hermetic contract test — TestV2ProbeMock's traversal: "/work/../../../etc/hosts" is the shape a live traversal fixture must reproduce.
