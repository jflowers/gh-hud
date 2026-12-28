---
tag: error-handling
author: jay-flowers
category: pattern
created_at: 2026-12-28T21:25:14Z
identity: error-handling-20261228T212514-jay-flowers
tier: draft
as_of: "gh-hud@0d7f9ed8401f990ee81c46bf0c1a5fdfcd22874b"
evidence:
  - "internal/dispatch/supervisor_run.go"
  - "internal/dispatch/release_due.go"
  - "gh-hud#1030"
---

Bound untrusted text at the producer, not at each consumer: clipping each refusal piece to refusalNoteBound=200 bytes inside joinRefusals means every downstream surface (stage reason, proposal note, persisted case JSON) composes from pre-bounded pieces, and the joined error's worst case becomes a computable constant (refusalJoinBound = 2*200 + len("refused: ") + len("; retry refused: ") = 426) that noAnswerSummary uses as its clip bound — so the display clip can never hide the retry's refusal. Wrapping both pieces in a small boundedRefusal type (Error() clips, Unwrap() preserves the chain; fmt.Errorf with two %w) keeps the rendered text byte-identical while errors.Is still reaches both causes — exact-string tests cannot see wrapping changes, only per-cause errors.Is assertions can.
