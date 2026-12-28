---
tag: supervisor-run-seams
author: jay-flowers
category: context
created_at: 2026-12-28T22:28:39Z
identity: supervisor-run-seams-20261228T222839-jay-flowers
tier: draft
as_of: "gh-hud@7729aa287581e61021a4effd357510b5b21a9b06"
evidence:
  - "internal/dispatch/supervisor_run.go"
  - "internal/dispatch/supervisor.go"
  - "internal/dispatch/release_due.go"
  - "internal/dispatch/release_due_test.go"
---

gh-hud internal/dispatch/supervisor_run.go seam map, valid at commit 7729aa2 (branch opsx/don-t-lose-a-valid-supervisor-answer-to, 2026-12-28): askAgent (line 744) now delegates config-file guarding to ensureSupervisorFile (line 720) and retry-prompt construction to retryPrompt (line 804); joinRefusals (line 698) formats both attempts' refusal texts into the "refused: <first>; retry refused: <last>" shape that lands in the case note. agentJSON keeps fence-first parsing and accepts a bare final JSON object only when the whole trimmed final message is exactly one JSON object; checkDecision (internal/dispatch/supervisor.go) and releaseAnswer.decision (internal/dispatch/release_due.go) clip over-long summaries to 300 chars with a visible clipping marker instead of refusing. The behavior pin is TestRelease20261226ReplayGetsV0_8_1 (internal/dispatch/release_due_test.go:559): replaying the two recorded 2026-12-26 answers must yield release v0.8.1, not NoAnswer. Future edits that rename refusal strings, reorder validation, or loosen the bare-object rule will break that test by design.
