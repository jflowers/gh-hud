---
tag: error-handling
author: jay-flowers
category: pattern
created_at: 2026-12-29T06:47:32Z
identity: error-handling-20261229T064732-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
---

In gh-hud, when a shared seam gains a typed error with caller-side handling (askAgent's Claude half returning *claudeFail, whose contract — waitSupervisorFailure → supWait → Case.Waiting → runner-unavailable alert plus FR-007's clamped rate-limit retry — is implemented at each caller), enumerate every caller against the new contract and pin the coverage per caller. In add-claude-code-as-a-supervisor-backend, five call sites wired it and three (planEpic, reviewPiece, readFinding — the epic, piece and finding kinds) did not, so kinds the spec bound to "ANY failure waits" failed silently on their generic error paths: no wait, no alert, no rate-limit clamp. Trusting only the call sites the implementation tasks happened to name leaves the configured-but-untested kinds outside the contract.
