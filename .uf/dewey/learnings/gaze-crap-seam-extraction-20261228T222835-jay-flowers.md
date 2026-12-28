---
tag: gaze-crap-seam-extraction
author: jay-flowers
category: pattern
created_at: 2026-12-28T22:28:35Z
identity: gaze-crap-seam-extraction-20261228T222835-jay-flowers
tier: draft
as_of: "gh-hud@7729aa287581e61021a4effd357510b5b21a9b06"
evidence:
  - "internal/dispatch/supervisor_run.go"
  - "internal/dispatch/release_due_test.go"
  - ".gaze.yaml"
---

In gh-hud on branch opsx/don-t-lose-a-valid-supervisor-answer-to (2026-12-28), the CI Gaze gate rejected PR #1045 because (*Dispatcher).askAgent in internal/dispatch/supervisor_run.go crossed the .gaze.yaml CRAP threshold of 15 (base 15.8, head 16.5) after dual-refusal retry handling was added. The fix that passed every gate extracted two seams from askAgent: ensureSupervisorFile, the read-compare-write guard that creates or refuses the agent and auto-question config files (GazeCRAP 4.1), and retryPrompt, the refusal-heading plus same-session-or-whole-brief choice builder (GazeCRAP 2.0). askAgent dropped to cx 11 / GazeCRAP 11.3 at 86.5% coverage while every error string and prompt stayed byte-identical. The pattern: when a complexity gate fires on a function that grew by absorbing guard and prompt-construction branches, pin behavior first with a golden replay test (TestRelease20261226ReplayGetsV0_8_1 in internal/dispatch/release_due_test.go), extract each self-contained step as a named helper, then verify with per-function gaze crap numbers compared against the base, not just the threshold.
