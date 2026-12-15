---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-15T22:58:59Z
identity: test-quality-20261215T225859-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
---

When a test change sets out to pin every guard arm of a guard function, the switch's default arm is a guard arm too. gh-hud's TestGateVerdictStands expansion pinned all four accepted verdict spellings, the empty-HeadSHA guard, and the readPosted error of verdictStands, but left the `default: return false` boundary without a case — while its changed header comment claimed the result "counts as that review, whatever spelling the verdict came in." The boundary is reachable from the producer's own contract (/uf.review-pr's --result verdict enum includes APPROVE_WITH_ADVISORIES, INCONCLUSIVE, UNAVAILABLE), so an unrecognized-spelling result silently falls to needs-you with nothing failing — and this repo's CI enforces no coverage threshold, so an unexecuted branch stays green and invisible. Pin the accepted-set boundary with a would-match standing answer behind it: if the switch is later broadened, the row flips to counted and forces a conscious decision; if the fail-safe is dropped, the row catches it. And keep the test's header comment inside what its cases verify — "whatever spelling" overclaims until the boundary case exists.
