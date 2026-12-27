---
tag: swarm-delegation
author: jay-flowers
category: gotcha
created_at: 2026-12-27T00:27:19Z
identity: swarm-delegation-20261227T002719-jay-flowers
tier: draft
as_of: "gh-hud@f7dc62b8bafdb8b9b410b1714bae33e079d4fdcb"
---

Delegating implementation tasks to child agent sessions on this stack (uf_delegate_command, cobalt-crush-dev, glm-5-3) fails stochastically with child_empty_response / "finish reason: length" — the child exhausts its output budget before making file edits. On the opsx/fix-wrapup-epic-guard-toctou run (2026-12-26) roughly one in four delegations died this way. What works: keep the delegated prompt compact (no pasted file bodies, just paths and the task), instruct the child to be economical, start editing within its first few tool calls, and cap its final report length; split a task whose prompt plus edits exceed the budget (production code and tests as separate delegations). Before retrying, always check git diff for partial edits from the dead run — a retry must not duplicate half-applied work.
