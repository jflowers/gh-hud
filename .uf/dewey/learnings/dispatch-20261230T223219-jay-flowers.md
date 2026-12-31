---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-30T22:32:19Z
identity: dispatch-20261230T223219-jay-flowers
tier: draft
as_of: "gh-hud@736114aea02a0d5c89768b058cbafb758c144aec"
evidence:
  - ".uf/artifacts/dispatch/4264c189-e1b1-4f7d-8eea-e3a18a66e471.json"
  - "internal/dispatch/ocversion.go"
  - "internal/dispatch/dispatch.go"
  - "internal/dispatch/supervisor_run.go"
---

A pre-start probe that gates a safety property needs fail-closed failure semantics at every call site. A "historical fallback" on probe failure silently skips the gate and re-opens the hole the gate exists to close. Seen reviewing gh-hud's v2 confinement: dispatchLocal and runOpencodeSupervisor fell back to major 1 when the opencode version probe failed, skipping the ensureV2Confinement pre-start gate, while the herdr path (majorFor) refused the dispatch on the same event — one probe, divergent failure handling, and the fallback path never verified the binary the launch went to. When adding a version-gated gate, audit every caller of the probe for its failure branch, not just its success branch.
