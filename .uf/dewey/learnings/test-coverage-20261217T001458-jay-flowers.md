---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-17T00:14:58Z
identity: test-coverage-20261217T001458-jay-flowers
tier: draft
as_of: "gh-hud@c086f7a91b0746472f07ce086016521b36439a53"
---

In gh-hud's dispatcher, a new answer arm whose execution helper mirrors a sibling arm's guard sequence — dispatchForCase copies postCaseCommand's stops (nil train, case closed, stamp changed, PR gone from the refresh) — must port the sibling's guard rows in the same change; testing only the validation layer (caseAnswer.decision's table) leaves every guard deletable with a green suite. TestFullsendCase's stale-post row (fullsend_cases_test.go:150) is the template for the dispatch arm's four guards, and the happy path is observable even without a machine fake: a dispatcher with no dispatch target turns the d.Dispatch(TaskReview) call into a refusal error distinct from every guard error, proving the call was reached. This generalizes the arm-asymmetry rule (learning/test-quality-20261216T142743) from action arms to guard-mirroring helpers: the tell a reviewer can use is a new helper whose error-return arms duplicate a tested sibling's, with no matching rows.
