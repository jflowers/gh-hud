---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-20T21:59:41Z
identity: test-coverage-20261220T215941-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud, a feature whose only production input is a newly added GraphQL query field (like baseRefName in prFields for stacked-PR auto-merge) needs the query string pinned with a strings.Contains(prFields, …) assertion (the TestThreadsQueryReadsLastBody/TestThreadsQueryReadsNewest pattern in internal/model/threads_test.go), not just the decode path. The decode tests hand-write JSON fixtures, so deleting the field from the query string silently reverts the feature with the whole suite green — CI's proto-check guards the proto definitions, not the GraphQL query — and the silent failure mode is exactly the user-visible bug the feature fixed (a stacked PR waiting forever for a manual merge). Reviewer tell: when every test for a new field either constructs model.Item literals or hand-writes the JSON response, the query-string link is the unguarded wiring, even when the decode, mapping, decision tables, and wire round-trip are all covered.
