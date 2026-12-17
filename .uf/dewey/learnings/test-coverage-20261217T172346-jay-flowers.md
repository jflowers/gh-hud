---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-17T17:23:46Z
identity: test-coverage-20261217T172346-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@f4733cfb6dd9d6f52bf843fe273fe49595fc4047"
evidence:
  - "internal/model/rulesets_test.go"
  - "internal/model/reviewask.go"
  - "internal/model/enrich.go"
---

When a PR adds a second implementation of a predicate the codebase already has, the new implementation's tests must restate the edge rows the sibling's tests pinned — inherited coverage is an illusion. gh-hud now expresses "my standing approval is of the head" three ways: askPR.texts' approvedHead (reviewask.go, which guards r.Commit != nil explicitly), latestMeaningful/myLatestApproves (which ignores commits), and the new myStandingVerdict → MyApprovedAt/MyApprovalStands (enrich.go/item.go). TestMyStandingApproval covers case-differing logins and head-moves but omits the nil-commit APPROVED row that the ask-side guard and TestBotReviewDue's "review without a commit" both treat as a real GitHub state; there, MyAppr stays true while MyApprovedAt reads "", the queue rule sees no standing approval, and the repeated no-op review loop the change exists to close re-opens silently — with no cross-field test pinning MyAppr against MyApprovedAt. Reviewer tell: the new helper's sibling in the same repo carries a nil-guard the new test file never mentions.
