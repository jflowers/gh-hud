---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-23T18:50:57Z
identity: test-coverage-20261223T185057-jay-flowers
tier: draft
as_of: "gh-hud@5687b3f3f2215169f13d84e45548c7cc3da6fa54"
---

When a Go test synchronizes a stub subprocess with a test goroutine through file-existence polling, the blocking side's wait budget must strictly exceed the polling side's. TestDispatchIn_CountsStartRecordedDuringAgentList polls for the `asked` file 500 × 20ms in the goroutine while the stub script waits for `answer` 500 × 0.02s — near-equal budgets. Under a CI stall past both budgets the script's wait (slightly shorter once per-iteration overhead lands) expires first: the script answers before the goroutine appends its record, and the test fails with the "(N starting)" slot refusal instead of the "(1 agents running)" registration-lag refusal it exists to assert — still a failure, but pointing at the wrong mechanism. Making the script's budget a multiple of the poll budget keeps the rendezvous deterministic in every interleaving.
