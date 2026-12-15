---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-15T14:18:17Z
identity: test-coverage-20261215T141817-jay-flowers
tier: draft
as_of: "gh-hud@d3f4fb2de1346ef0d13708d37e3bf8ee649d530a"
---

In gh-hud's internal/dispatch tests, a ghQuery stub that unmarshals a canned GraphQL answer without inspecting the query text leaves the query's field list unguarded: dropping a field from the query string (headRefOid, state, url, commit { oid } in reviewPostedQuery) keeps every test green while the feature silently matches nothing in production, because the stub populates the very struct fields the query no longer requests. When a change adds GraphQL query fields, extend the existing query-text assertions (the strings.Contains(q, ...) pattern used at 32 stub sites across internal/dispatch, e.g. TestCheckReviewPosted) instead of adding query-blind stubs — the hand-fed double is the same gap as learning/test-coverage-20261214T195248-jay-flowers' hand-fed cache, one layer down at the wire.
