---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T16:20:37Z
identity: test-coverage-20261216T162037-jay-flowers
tier: draft
as_of: "gh-hud@12ee9a2c30b4ec10d06830f26a6fae3acc3ff602"
---

A canned-response wire test that scripts only the accepting answer leaves the gate call-site unguarded. gh-hud's review-ask wire tests (PR #358 re-review) pin the exact GraphQL query text, the askBatch=10 boundary, partial-results-with-aggregated-error, and the roleCache TTL — but every scripted REST role response returns an asking role ("maintain"), so deleting the `if roleAsks(role, perm)` check inside fetchReviewAsks keeps the whole suite green: TestRoleAsks still passes because the predicate itself works; the call site regressed. When a wire test stubs an authorization-ish lookup, script the rejecting answer too — one row where the response says "read" and the PR is absent from the result with no error, next to the accepting row. This is the query-blind-stub learning (test-coverage-20261215T141817) one layer up: the double must vary payload outcomes, not just populate fields.
