---
tag: epic-pipeline-routing
author: jay-flowers
category: decision
created_at: 2026-12-29T22:14:15Z
identity: epic-pipeline-routing-20261229T221415-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@a9bdd44c"
evidence:
  - "openspec/changes/let-an-epic-choose-its-pipeline-not-only/specs/epic-pipeline-routing/spec.md FR-006"
  - "openspec/changes/let-an-epic-choose-its-pipeline-not-only/design.md D2-D3"
  - "internal/dispatch/pipelines.go pipelineFor"
  - "internal/dispatch/epic_run.go labelsUnknownWhy"
  - "internal/dispatch/epic_run_test.go withEpic"
---

gh-hud epic-pipeline-routing (task 3.2): `Dispatcher.pipelineFor(epicRef, it)` fails closed when `epic.LabelsKnown == false` — Why "epic labels not confirmed" — even when a valid org pipeline exists. This is deliberately different from node labels: `placesByLabel` (piece placement, #140) treats unknown node labels as not-matching and falls through, but epic labels ARE the routing input, and treating unknown as empty would silently route the whole epic to org/default — the fallback the spec explicitly rejects (design D2/D3). Blast radius is every piece and PR of the epic, so nothing starts and the row needs you. Companion guard: a missing epic returns Why "epic not found" (defensive — real callers resolve the epic first). Test fixture consequence: `withEpic` in internal/dispatch/epic_run_test.go sets LabelsKnown: true (a just-checked epic read its labels, empty = confirmed none) so the ~30 existing piece-start tests keep passing; a test wanting unread labels sets d.epics[0].LabelsKnown = false explicitly. The dispatch 4-tuple (name, p, why, ok) mirrors config's EpicsConfig.PipelineFor; stepTask threads why into runnerUnavailableError so noteRunner/RunnersDown carry it (task 4.1 asserts the alert text).
