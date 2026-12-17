---
tag: review-queue
author: jay-flowers
category: pattern
created_at: 2026-12-17T17:23:43Z
identity: review-queue-20261217T172343-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@f4733cfb6dd9d6f52bf843fe273fe49595fc4047"
evidence:
  - "internal/model/enrich.go"
  - "internal/model/item.go"
  - "internal/model/rules.go"
---

In gh-hud, queue-eligibility logic keyed on a GitHub review's commit breaks silently when GitHub returns a null review commit: reviewNode.Commit is a pointer and myStandingVerdict maps nil to the same "" as never-reviewed, so MyApprovalStands() reads false and the PR re-enters the review queue every sweep, repeating no-op review runs — with no rule detail distinguishing the unknown-commit state from never-approved. When a gate needs "which commit this review was on", fall back to comparing the review's submittedAt against the head commit's date (a PR review is submitted against the current head), or render a distinguishing rule detail so the residual state stays observable.
