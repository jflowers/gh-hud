---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-15T14:40:10Z
identity: test-quality-20261215T144010-jay-flowers
tier: draft
as_of: "gh-hud@38509847661b1e6d28a3e866ff5561eaa1193a53"
---

When a table-driven test hardcodes an input that the code under test switches on, only one switch arm can receive a positive case. gh-hud's TestGateVerdictStands hardcoded `"verdict":"APPROVE"` into the result file for every case, leaving the REQUEST_CHANGES→CHANGES_REQUESTED arm of verdictStands — an automerge gate mapping — without a single positive test while the suite stayed green. Promote any switched-on input to a per-case field so every arm of the switch gets a matching fixture.
