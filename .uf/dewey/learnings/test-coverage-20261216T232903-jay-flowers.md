---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T23:29:03Z
identity: test-coverage-20261216T232903-jay-flowers
tier: draft
as_of: "gh-hud@e7900f755948d2663c4ef7e289e0e57ebe97fe0a"
---

In gh-hud's dispatch package, a supervisor answer kind that must reach Dispatcher.Dispatch — which needs a machine — can be driven end-to-end in tests without one: set opts.HumanGate to a label carried by the case's PR so Dispatch itself refuses with an error naming the label and the PR ref. Asserting that exact refusal (proposal Status ProposalRefused, Note containing `"<gate>" label` and repo#num) proves the dispatch ran for the case's PR on every path — the run (runFullsendCase), settle (Approve), and the guard pass-through — with the gate as the observable seam. TestFullsendCaseDispatch, TestFullsendSettleDispatch, and TestFullsendDispatchGuards in fullsend_cases_test.go are the template; the success path still needs a machine-level seam, which is a separate, documented deferral.
