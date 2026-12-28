---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-28T22:10:49Z
identity: review-dispatch-20261228T221049-jay-flowers
tier: draft
as_of: "gh-hud@c3d3101a98535d5906da8424daf67286b394feee"
evidence:
  - "dispatch:0130bb16-88d2-4f81-9917-a4f2e5f4720d"
  - "dispatch:b405a47f-1704-4964-8966-4f27b2296e91"
  - "openspec/changes/re-draft-review-replies-only-when-a-wait/tasks.md"
---

In gh-hud review dispatch, capture_review_diff includes untracked files only under the feature dir (openspec/changes/<name>/ or specs/<NNN-name>/). A new source or test file created outside the feature dir (e.g., internal/model/pr_test.go) is silently excluded from the review diff: every Divisor reviewer receives a manifest without it, while tasks.md and the walkthrough still claim it. Cross-check the diff manifest against the tasks.md file list before dispatching review, and explicitly stage such files so the PR cannot silently drop them — a dropped test file still passes CI, so nothing downstream catches it.
