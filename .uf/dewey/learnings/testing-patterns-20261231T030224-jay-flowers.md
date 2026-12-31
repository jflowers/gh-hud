---
tag: testing-patterns
author: jay-flowers
category: gotcha
created_at: 2026-12-31T03:02:24Z
identity: testing-patterns-20261231T030224-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/8d8c9f42-5e97-4cde-96c3-3630fa59ec2b.json"
  - "internal/dispatch/v2probe.go"
  - "internal/dispatch/v2probe_test.go"
---

Raw string concatenation preserves literal '..' traversal segments for permission-layer testing; filepath.Join Clean-collapses them to the resolved target and silently re-tests the direct external read, creating vacuous traversal coverage. Pin the literal '..' shape with a hermetic layout assertion (strings.Contains '/../') so a Join regression fails without the live binary.
