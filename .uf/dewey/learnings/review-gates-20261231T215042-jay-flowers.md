---
tag: review-gates
author: jay-flowers
category: gotcha
created_at: 2026-12-31T21:50:42Z
identity: review-gates-20261231T215042-jay-flowers
tier: draft
as_of: "gh-hud@9817cc154013df8688fb5b68cbb43981ca92c217"
evidence:
  - "dewey:.uf/artifacts/dispatch/2f902373-f900-4d66-ba18-f4e4e7b2cf91.json"
  - "dewey:.uf/artifacts/dispatch/5c14a7a0-8b10-4d45-8a92-a4d089ac28ef.json"
  - "internal/hub/hubtest/fake.go"
---

gh-hud's /uf.unleash code review gate counts every HIGH severity finding as requiring changes even when the reviewer marked it defer. On branch 259-delegate-decisions-by-kind (2026-12-31), round 2 of the council review consolidated to REQUEST CHANGES over a single HIGH finding that divisor-entropy itself had marked action:defer with a follow-up issue — the hubtest fake's LCOM4 delta +4. The mechanics that fixed it: vibe-check's LCOM4 graph counts only exported methods on exported types as nodes, and a method call creates no edge, so each thin `return f.call(...)` one-liner the hub.Backend interface grew became its own singleton component; making the four new methods take f.mu directly (a `f.mu.Lock()` selector records the Fake.mu field edge) and appending through an extracted appendLocked helper (call() keeps its exact behavior, call strings unchanged) joins them to the component Called/SetSnap/Snapshot already share — 51 back to the base 47, delta zero, no behavior change. A scratch lcomdump build of vibe-check's LCOM4 walker reproduces the gate's per-package numbers exactly when `vibe-check analyze` itself trips on testdata (its TS adapter misfires on internal/dispatch/testdata/feedback-triage-golden.ts), which is how to pre-verify a cohesion fix before paying for the next dispatch.
