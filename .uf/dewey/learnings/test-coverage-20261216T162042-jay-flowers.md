---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T16:20:42Z
identity: test-coverage-20261216T162042-jay-flowers
tier: draft
as_of: "gh-hud@12ee9a2c30b4ec10d06830f26a6fae3acc3ff602"
---

A scope boundary enforced only by a search-string qualifier, while the code-level predicate expressing it goes uncalled, reads as enforced but is untestable through behavior. gh-hud's review-ask feature limits asks to ReviewAskOrgs ("in fullsend-ai", per the README), but no downstream gate — Item.Asked, InReviewScope, autoWants, noRoundLimit — checks the org; the boundary lives solely in FetchAll's untested "review-asks" search construction, and InReviewAskOrg, the exported predicate written to express it, is dead code with zero callers in the PR that introduced it. Tell: grep the diff for the boundary predicate's call sites — zero callers means the boundary is string-enforced, invisible to every behavioral test, and the predicate misleads readers into assuming code-level enforcement. Fix by wiring the predicate into the downstream gate and pinning inside/outside-org rows, or deleting it and pinning the search qualifier itself.
