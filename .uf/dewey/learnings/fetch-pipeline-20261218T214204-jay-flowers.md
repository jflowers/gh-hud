---
tag: fetch-pipeline
author: jay-flowers
category: pattern
created_at: 2026-12-18T21:42:04Z
identity: fetch-pipeline-20261218T214204-jay-flowers
tier: draft
as_of: "gh-hud@a0ba9f0ea31059d164772486f92908c5e69a7611"
---

When two concurrent search sections can match the same subject and both need a detail read, dedupe the read, not just the result: filter the incoming node list against a shared seen-set under the section mutex and run the fetch outside the lock, so one refresh reads each subject once while sections stay parallel (gh-hud's readAsks in FetchAll for the mentions and user-review-requested searches).
