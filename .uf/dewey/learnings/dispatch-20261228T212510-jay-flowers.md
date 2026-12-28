---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-28T21:25:10Z
identity: dispatch-20261228T212510-jay-flowers
tier: draft
as_of: "gh-hud@0d7f9ed8401f990ee81c46bf0c1a5fdfcd22874b"
evidence:
  - "gh-hud#1030"
  - "internal/dispatch/supervisor_run.go"
  - "internal/dispatch/release_due.go"
  - "openspec/changes/don-t-lose-a-valid-supervisor-answer-to/design.md"
---

A structurally valid agent answer refused on FORM (not substance) is lost for good when the retry budget is one: on 2026-12-26 gh-hud's supervisor correctly answered "release v0.8.1" and lost it twice — first to a >300-character summary refusal, then to a missing-json-fence refusal — because agentJSON only accepted fenced blocks and checkDecision refused over-long summaries. Validation sitting between an autonomous agent and its action should refuse on substance (wrong tag, unknown case, too many options) and accept-and-annotate on form: agentJSON now takes a bare single JSON object (isSingleJSONObject), and clipSummary clips summaries to 300 runes with a "… [clipped]" marker. Two corollaries: (1) when both attempts refuse, surface BOTH refusals (joinRefusals "refused: <first>; retry refused: <last>") — showing only the second hid the first cause; (2) supervisor run logs (~/.local/state/gh-hud/supervisor/runs) are the incident-recovery path; when they are absent, reconstruct replay fixtures from the incident narrative and assert the OUTCOME (decision stands), not the path — TestRelease20261226ReplayGetsV0_8_1 passes with either attempt succeeding.
