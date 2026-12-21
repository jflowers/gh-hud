---
tag: release-cutting
author: jay-flowers
category: gotcha
created_at: 2026-12-21T16:50:13Z
identity: release-cutting-20261221T165013-jay-flowers
tier: draft
as_of: "gh-hud@39fce3507344cb9a1fbcd213c040a025d66f93f9"
---

A "no X is running" guard built from a platform's run-status allowlist fails open for any status the list omits — GitHub Actions reports approval-pending runs with status "action_required", which an allowlist of queued/in_progress/waiting/pending/requested treats as finished, letting a second dispatch through while the first awaits approval. Build such guards by negation (everything except "completed" is active) or test them against the platform's full status vocabulary, and pin the approval-pending status as a test row whenever the guard backs a one-at-a-time invariant (gh-hud PR #553's runningCheck in internal/releases/run.go).
