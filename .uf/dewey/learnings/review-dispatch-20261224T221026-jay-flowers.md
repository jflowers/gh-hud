---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-24T22:10:26Z
identity: review-dispatch-20261224T221026-jay-flowers
tier: draft
as_of: "gh-hud@7921c95c2f090ff40911cc032de9a3b36bc3a0c6"
---

capture_review_diff assembles tracked changes plus untracked files only under the feature dir (openspec/changes/<name>/) — new implementation files elsewhere in the tree are invisible to the review diff until staged. In gh-hud's release-walkback-observability review, 9 of 24 changed files (retry.go, validate.go, and 7 test files) were missing from the first captured diff until git add staged them. Stage new code files before capturing a review diff, or the review council sees an incomplete change.
