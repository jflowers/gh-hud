---
tag: github-api
author: jay-flowers
category: gotcha
created_at: 2026-12-20T20:42:20Z
identity: github-api-20261220T204220-jay-flowers
tier: draft
as_of: "gh-hud@449c0dba24e9980c369c65072f732d3a99d7488e"
---

GitHub's compare endpoint (repos/{owner}/{repo}/compare/{base}...{head}) returns ahead_by as the full count but caps its commits array at 250 entries. Any tally, oldest-commit date, or tag derivation computed from that array is a silent under-count for repos more than 250 commits ahead — the exact repos a release-due detector most needs to describe. Detect truncation with ahead_by > len(commits) and treat the tally as a lower bound (skip count-based gates, flag the truncation in downstream briefs) rather than presenting it as complete.
