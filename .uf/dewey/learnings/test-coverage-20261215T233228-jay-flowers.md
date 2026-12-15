---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-15T23:32:28Z
identity: test-coverage-20261215T233228-jay-flowers
tier: draft
as_of: "gh-hud@0ee8f41468e06fd096dbf6d95472128ddc175a9c"
---

In gh-hud's dispatch tests, a table row added to reach a fail-safe guard arm must be able to fail when that guard is deleted. When the guard's removal falls through to a downstream check that fails identically — verdictStands' empty-HeadSHA guard falls through to standing("") → nil (reviewposted.go:86), and its readPosted-error guard falls through to a zero-value postedPR whose standing() is nil — line coverage alone cannot detect the regression; mutation-testing the guard survives. Two mock techniques close the gap: for error-path rows, populate out with a matching standing answer AND return the error (readPosted really can return populated data alongside an error, reviewposted.go:77-78), so a mutant that ignores the error counts the result and fails the row; for short-circuit rows, assert zero ghQuery calls via a counter (the `asked` pattern from reviewposted_test.go).
