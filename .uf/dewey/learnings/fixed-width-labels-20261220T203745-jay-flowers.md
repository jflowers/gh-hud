---
tag: fixed-width-labels
author: jay-flowers
category: context
created_at: 2026-12-20T20:37:45Z
identity: fixed-width-labels-20261220T203745-jay-flowers
tier: draft
as_of: "gh-hud@449c0dba24e9980c369c65072f732d3a99d7488e"
---

gh-hud's Agents-tab status truncation gap (learning/fixed-width-labels-20261216T140706-jay-flowers) is closed by PR #575: TestShortStatus_FitsTheStatusColumn (internal/ui/agents_test.go) pins shortStatus's label for every dispatch.RunStatus value (all seven, verified against finish.go's enum) and its padded fit into the agStatusW column, widened 9→10 for "superseded". The earlier observation that "no test fails on the truncation" no longer holds; a status wider than the column now fails the suite — though an over-wide table row panics in strings.Repeat on the expected side before the clean error fires. Adding a RunStatus still requires a new table row to keep the enum fully covered; nothing enforces table completeness against the enum.
