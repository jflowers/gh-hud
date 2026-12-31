---
tag: state-dir
author: jay-flowers
category: gotcha
created_at: 2026-12-31T21:13:18Z
identity: state-dir-20261231T211318-jay-flowers
tier: draft
as_of: "gh-hud@e0bdc5e8c912d11cb6b0e27cd45650239b5ebac6"
evidence:
  - "dewey:.uf/artifacts/dispatch/2f902373-f900-4d66-ba18-f4e4e7b2cf91.json"
  - "internal/dispatch/delegation_state.go:246"
---

In gh-hud, a control-surface command that flips an in-memory flag and then persists it must wrap its persist error with the live state, or the operator reads exit 1 as "the command failed" while the flag already moved: dispatch's PauseDelegation/ResumeDelegation return the bare "write delegation_pause.json: ..." so `gh-hud supervisor pause` reports failure while the brake holds in the running hub — and a restart silently resumes delegation the README calls unconditionally durable. The wrap belongs at the dispatcher seam ("the brake holds in this hub; a restart loses it: %w") so every surface — the supervisor CLI, the hub API, the TUI — inherits the framing instead of each caller re-deriving it.
