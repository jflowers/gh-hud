---
tag: operational-readiness
author: jay-flowers
category: pattern
created_at: 2026-12-31T19:29:59Z
identity: operational-readiness-20261231T192959-jay-flowers
tier: draft
as_of: "gh-hud@60b6de37af1da0613adcc27ba3d2788896d44ea0"
evidence:
  - "dewey:.uf/artifacts/dispatch/b7dcf181-6f2a-43d7-8367-8be96cb5691c.json"
  - "internal/dispatch/objection_window.go:305"
---

A review gate for any change that ships a new operator workflow end to end (config key → automatic action → notification → CLI/API exit): grep for production callers of the workflow's entry function before accepting tests as evidence of wiring. In gh-hud's 259 delegation change, the entire objection-window subsystem (open guards, 08:00-20:00 counted-time evaluation, approve/object/elapse exits, durable registry, snapshot field, hub alert, supervisor CLI) passed a full test suite and pre-flight, yet `openObjectionWindow` had callers only in _test.go files — the epic council was never convened in production, so `delegate = ["epic_plan"]` silently did nothing while README, CHANGELOG and quickstart documented the workflow as working. The only in-code trace of the gap was a `//nolint:unparam` comment ("the production caller this seam waits for; until it lands"). Tests exercise the seam; only a caller graph proves the workflow starts. Check that every newly documented operator-facing behavior has at least one non-test call site reachable from config or a hub pass.
