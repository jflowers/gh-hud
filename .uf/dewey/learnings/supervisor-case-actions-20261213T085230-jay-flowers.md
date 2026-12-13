---
tag: supervisor-case-actions
author: jay-flowers
category: pattern
created_at: 2026-12-13T08:52:30Z
identity: supervisor-case-actions-20261213T085230-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "dewey:internal/dispatch/supervisor_action.go"
  - "dewey:internal/dispatch/supervisor_execute.go"
  - "dewey:internal/dispatch/supervisor_execute_test.go"
---

T052 audit (gh-hud #322, branch 001-supervisor-case-actions): FR-008's structural-operation allowlist is enforced as a closed set at every layer — Validate's switch (all six kinds enumerated, default refuses), checkDecision's per-action Validate delegation, Tier's fail-safe (out-of-set → TierImmediate, never silently undoable), and execImmediate's typed switch whose default arm answers ErrNotWired with no backend call. The one genuine gap was the unpinned execution default arm: no test touched ErrNotWired or the undo-tier "not an undoable kind" fallback. The pin is TestExecuteCaseAction_StructuralKindRunsNothing in supervisor_execute_test.go: for each of merge/close/branch_protection, hand-attach the structural kind over a live inbox-applied escalate (the established agedFacts/malformed-test pattern: swap d.train.live[caseID].Actions under d.mu, keeping the inbox-stamped Facts so the FR-015 liveness re-check passes), tap through the public ExecuteCaseAction, assert errors.Is(err, ErrNotWired), nil result, and nothingRan on the fake GitHub. Per-kind duplicates at checkDecision intake or TestTier_Mapping for close/branch_protection are churn: both layers enforce through a single already-pinned code path (one delegation line calling Validate, one boolean condition), so any regression fails the existing "merge" pin identically.
