---
tag: lean-agents
author: jay-flowers
category: gotcha
created_at: 2026-12-29T01:11:13Z
identity: lean-agents-20261229T011113-jay-flowers
tier: draft
as_of: "gh-hud@e9ec121b1b3d516f42b3194ac9a9a6e8e40c3a29"
---

Sentinels inferred from argument arity carry a distant, unpinned contract. gh-hud's leanNote returns args[0] as a lean run's prompt note (replacing the resume note) when the dispatch argument slice has exactly one element. This is correct only because taskCommand returns nil args for lean tasks, making startLeanPiece's dispatchWith prep the only one-argument lean caller — an invariant living in another file with no test naming it. A future dispatchWith caller on a lean task returning one argument would silently swap the resume note for that argument, and only the recorded prompt hash would change. Prefer an explicit field (runStart.note set by the piece path) over arity inference, or pin the contract with a test that fails if a lean task ever gains non-nil command args.
