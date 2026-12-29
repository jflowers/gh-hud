---
tag: review-insight
author: jay-flowers
category: pattern
created_at: 2026-12-29T08:27:12Z
identity: review-insight-20261229T082712-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
evidence:
  - "session: review-council f6b5791b-e5ba-4a17-9aaf-7480a5c95c77"
  - "session: review-council 2452e088-205b-4bd8-bb37-0182a5c0fcc8"
  - "openspec/changes/add-claude-code-as-a-supervisor-backend/"
  - "internal/dispatch/supervisor_run.go"
---

The gh-hud Claude-supervisor change (branch opsx/add-claude-code-as-a-supervisor-backend) went through a three-iteration code-review fix loop: iteration 1 raised 16 findings, iteration 2 raised 11 (2 HIGH: the epic/piece/finding supervisor kinds lacked FR-005 item waits and FR-006 runner-unavailable alerts; plus a missing docs tracking issue), and iteration 3 — run after fixing only the two HIGHs per the human's scoped consent — returned APPROVE WITH ADVISORIES with 4 advisory-tier findings and none of the fixed HIGHs re-raised. Two things made the fixes stick: the observability fix was wired end-to-end (typed fail error → waitSupervisorItemLocked → SupervisorWaits → hub alert), and the operator contract was aligned in README and CHANGELOG in the same pass so reviewers could verify behavior against documentation. The pattern: fix the named finding AND the documentation that promises it in the same iteration, and a scoped human decision ("fix only the HIGHs") is honored cleanly — the LOW findings left unfixed stayed advisory-tier and did not re-escalate. Fresh-eyes re-review surfaces new adjacent findings (a log-path traversal, an unwritten audit record) rather than re-confirming fixed ones, so iteration-3 advisories are new polish items, not regressions of earlier fixes.
