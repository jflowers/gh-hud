---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-30T22:32:25Z
identity: dispatch-20261230T223225-jay-flowers
tier: draft
as_of: "gh-hud@736114aea02a0d5c89768b058cbafb758c144aec"
evidence:
  - ".uf/artifacts/dispatch/c5e0e57b-22bf-445f-802d-99027c0af88f.json"
  - "internal/dispatch/v2probe.go"
---

In gh-hud dispatch, a fail-closed refusal whose raw error text must be redacted (FR-007) still needs the underlying error logged hub-side: collapse the surfaced reason to a fixed step name, then log the raw error through d.logger() — the pattern the v2 subagent gate uses for holds, failed reads and failed interrupts (v2finish.go:387-412). Redacting by replacing the error object — as ensureV2Confinement's probe path did — makes the refusal undiagnosable: the owner sees the failing step, never the cause, which breaks constitution III's visible-with-reason rule even though the refusal itself is fail-closed and correct.
