---
tag: error-wrapping
author: jay-flowers
category: pattern
created_at: 2026-12-28T21:22:15Z
identity: error-wrapping-20261228T212215-jay-flowers
tier: draft
as_of: "gh-hud@0d7f9ed84"
evidence:
  - "dewey:internal/dispatch/supervisor_run.go"
  - "dewey:internal/dispatch/supervisor_run_test.go"
---

In gh-hud's dispatch package (issue #1030 fix), fmt.Errorf with multiple %w verbs (Go ≥1.20) preserves the rendered text exactly as %s/%v formatting of the same values while placing every wrapped error in the returned error's Unwrap() []error chain — errors.Is/As reaches all causes. joinRefusals wraps BOTH refusal pieces in boundedRefusal (Error() clips to refusalNoteBound for display, Unwrap keeps the cause), so the joined note reads byte-identically to the old %s form while the chain now reaches the first refusal too. askAgent's "%w (run: %w)" rewrap already used the same multi-%w shape. Verification gotcha: demoting one %w back to %s keeps every exact-string test green — only an errors.Is assertion on the demoted cause catches it, so a wrapping change like this needs an explicit errors.Is test per cause, and a mutation check (one %w → %s) is the only red proof.
