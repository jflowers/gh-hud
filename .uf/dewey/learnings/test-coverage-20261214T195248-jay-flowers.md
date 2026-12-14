---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-14T19:52:48Z
identity: test-coverage-20261214T195248-jay-flowers
tier: draft
as_of: "gh-hud@61e2110d804648a430ca883cbcb69ca07bbe5923"
---

In gh-hud's dispatcher, a feature that adds a per-pass cache read (readFullsendReviews -> fsReviews) wired into AutoDispatch before superviseAndRebuild needs at least one test driven through AutoDispatch itself with a counting ghQuery stub. Tests that call the reader directly and hand-feed the cache leave three things unguarded: dropping or reordering the wiring call (the feature silently reverts to supervisor cases with a green suite), the once-per-head skip (a GraphQL query per held PR per pass), and the re-read after a head move (the gate -> /fs-fix -> new-head -> re-settle loop). TestFullsendFixByRule (fullsend_cases_test.go) is the established pass-level pattern; TestFullsendReviewScope's read-counting ghQuery stub extends naturally to assert once-per-head across repeated passes.
