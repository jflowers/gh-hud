---
tag: review-dispatch
author: jay-flowers
category: context
created_at: 2026-12-29T08:27:01Z
identity: review-dispatch-20261229T082701-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
evidence:
  - "session: review-council f6b5791b-e5ba-4a17-9aaf-7480a5c95c77"
  - "/tmp/opencode/gaze-report.md"
---

When /uf.unleash reviews an uncommitted-local change (no PR, no CI check runs), the gaze CI report slot can still carry gaze data: run the CLI directly over the working tree — gaze report ./... --format=markdown --coverprofile=coverage.out — with the pre-flight soft gate's fresh coverage profile, then pass the report through the dispatch gaze_ci_report slot with provenance head_sha set to the commit the working tree is based on and run_id and conclusion null. The report injects only into divisor-gaze-testing's prompt. If the gaze-reporter subagent is unavailable (subagent depth limit), running the CLI directly is a complete substitute: the deterministic CRAP/coverage report is what the reviewer needs; only the short prioritized judgment layer is lost, and the dispatcher's review_context can note the provenance instead.
