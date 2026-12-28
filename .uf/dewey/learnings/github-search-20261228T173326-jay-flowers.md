---
tag: github-search
author: jay-flowers
category: gotcha
created_at: 2026-12-28T17:33:26Z
identity: github-search-20261228T173326-jay-flowers
tier: draft
as_of: "gh-hud@f0640b3b2c10b4bde6bd4dbb5a890b467ba658e5"
---

GitHub search qualifier `user-review-requested:@me` restricts Review to PRs requesting the authenticated user by name, unlike `review-requested:@me` which also matches any team the user belongs to via CODEOWNERS; the distinction is critical for orgs where CODEOWNERS adds a team to most PRs, causing Review to return pages of ambient team requests instead of direct requests.
