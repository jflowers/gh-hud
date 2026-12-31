---
tag: error-handling
author: jay-flowers
category: pattern
created_at: 2026-12-30T22:32:26Z
identity: error-handling-20261230T223226-jay-flowers
tier: draft
as_of: "gh-hud@736114aea02a0d5c89768b058cbafb758c144aec"
evidence:
  - ".uf/artifacts/dispatch/cfa5795d-5e7c-4447-b58a-65bf0c74c166.json"
  - "internal/dispatch/v2probe.go"
  - "internal/dispatch/v2refuse_test.go"
---

A fail-closed refusal whose surfaced reason is deliberately redacted (no host paths, home dirs, or hostnames) stays diagnosable only when the raw cause reaches a second channel first: gh-hud's ensureV2Confinement (internal/dispatch/v2probe.go) logs "dispatch: v2 confinement probe could not run: %v" hub-side via d.logger() before collapsing the error into the redacted v2ConfinementError, so FR-007 redaction never hides the diagnosis. Pattern: collapse-to-redacted must happen after the raw error is logged, and a mutation-checked test pins the log line so the two-channel visibility cannot be silently dropped.
