---
tag: dispatch-testing
author: jay-flowers
category: pattern
created_at: 2026-12-30T11:57:18Z
identity: dispatch-testing-20261230T115718-jay-flowers
tier: draft
as_of: "gh-hud@c439f776fa1e3514c68ad9ef6016a0cbcd1761b2"
evidence:
  - "internal/dispatch/delegation.go"
  - "internal/dispatch/delegation_test.go"
  - "commit c439f776"
---

A fail-closed guard branch can be deletion-green when a fallback also refuses for every realistic input: gh-hud's facts re-check seam refused a missing case through the fingerprint compare alone, because real proposal facts (PRs, stamp, base OID) never equal the empty facts of the zero Case a failed lookup falls back to — so no realistic flow test could fail with the branch removed. Pin such a branch with the degenerate input the fallback would accept: an empty CaseFacts proposal over a case the refresh no longer shows is the one row that fails when the branch is deleted (constitution VI). Verify the pin by actually deleting the branch and watching the row go red before restoring it.
