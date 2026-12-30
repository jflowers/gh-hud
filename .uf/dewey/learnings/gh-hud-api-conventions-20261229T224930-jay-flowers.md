---
tag: gh-hud-api-conventions
author: jay-flowers
category: reference
created_at: 2026-12-29T22:49:30Z
identity: gh-hud-api-conventions-20261229T224930-jay-flowers
tier: draft
as_of: "gh-hud@f1ab74738f0fe5e225af27c4f63d95179cea46aa"
---

In gh-hud, new proto/API fields are covered by internal/api/convert_test.go's reflection-based TestRoundTrip filler, which recursively sets every exported field (allocating pointers) with distinct non-zero values and diffs the round trip — so a new field on a type reachable from a round-tripped type (e.g. dispatch.Case via hub.Snapshot.Cases, dispatch.Proposal via Case.Proposal) is covered without any test edit. Grepping internal/api tests for the field name to verify AGENTS.md's four-thing rule returns nothing even when coverage exists; verify reachability from a round-tripped type instead of grepping.
