---
tag: gaze-gate
author: jay-flowers
category: pattern
created_at: 2026-12-30T17:07:35Z
identity: gaze-gate-20261230T170735-jay-flowers
tier: draft
as_of: "gh-hud@b0dda151294ebad6c48f21dd970b0355da89bb90"
evidence:
  - "session: T050 gaze gate replication"
  - "gaze v2.11.0 internal/quality/mapping.go traceMutations/resolveSSAValueToObj"
  - "probe /tmp/opencode/probe-gaze/src/mut"
  - ".gaze.yaml thresholds"
  - ".github/workflows/ci.yml coverage floor"
---

gh-hud Gaze gate (v2.11.0): when a PR adds a receiver-field mutation to an existing method (e.g. SetOptions' delegableKinds), GazeCRAP regresses because the new effect lowers contract coverage — and receiver-mutation effects NEVER map to assertions in this gaze version (verified with a minimal probe: even `s.First != 3` on the direct receiver fails with no_effect_match; only ReturnValue effects map, via the LHS of the assignment that receives the target call). Fix options in order: (1) reduce the function's cyclomatic complexity by extracting a coherent helper — the regression check only fires when head score > threshold AND head score > base score, and the extracted helper is gated as a NEW function on line-coverage CRAP + cognitive GazeCRAP (not contract coverage), so small well-covered helpers pass; (2) asserting the receiver field directly does NOT help — gaze cannot map it. Regression math: GazeCRAP = cc²·(1−contractCov)³ + cc; existing-function violation iff head > threshold (15) AND head > base. Also: `gaze quality <pkg> --target 'FuncName' -v` (no --coverprofile flag on quality; auto-discovers) dumps per-test effect mappings — the fastest way to see which effects map.
