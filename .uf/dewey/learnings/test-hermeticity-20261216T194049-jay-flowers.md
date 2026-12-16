---
tag: test-hermeticity
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:40:49Z
identity: test-hermeticity-20261216T194049-jay-flowers
tier: draft
as_of: "gh-hud@dbf889d6c6fb302d260ebc1502368588d40186b7"
---

In gh-hud dispatch tests, a hermeticity stub that returns an unconditional nil also hides wiring. PR #396's prepareRules hook exists so no dispatch-package test writes the real $HOME (the org-names rule) — but because the stub neither records calls nor takes an error, no test can observe that the wantsOrgRules(it) gate calls it for guarded repos only, or that its error refuses the dispatch. The predicate, the writer, and the pane/env helpers each pass unit tests while the gate connecting them can be deleted without a failing test. The established seam pattern (busyAgents from the TestTrimOpencodeAuto fix) already solves this: make the hook a per-instance field, have newTestDispatcher install a recording stub, and let one pass-level test inject a call log and an error to assert both the gating and the failure semantics.
