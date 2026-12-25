---
tag: ci-automerge
author: jay-flowers
category: pattern
created_at: 2026-12-25T18:17:15Z
identity: ci-automerge-20261225T181715-jay-flowers
tier: draft
as_of: "gh-hud@3f1bcf7295639838fb8124b5dcbb4e22e8c22a01"
---

Approval-driven Dependabot automerge through a reusable workflow (trusted_reviewers plus pull_request_review [submitted, dismissed] triggers) moves the human veto from 'request changes' to 'dismiss the trusted review': when only the trusted reviewer's latest review gates the merge, a human's changes-requested review does not block an approval. The caller's workflow header comment is then the only durable runbook — PR bodies are not runbooks, and repo-ops automation rarely has PLAN/README/CHANGELOG coverage — so the header must state the stop path: which reviews gate the merge, that dismissing the approval re-evaluates and holds it, and that a new head needs a new approval. Review such PRs for the human intervention lever in the header, not just the happy path; the reusable workflow's gating and disarm-on-dismissal semantics live out-of-repo and stay unverifiable at review time until the upstream repo is declared a sibling.
