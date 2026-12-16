---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T23:34:32Z
identity: test-coverage-20261216T233432-jay-flowers
tier: draft
as_of: "gh-hud@f85776abd30f561a0724eb5a36265438722ed8a9"
---

When an explain/display function gains the per-command filter its sibling action function already had, port the sibling's boundary rows too — homogeneous all-in/all-out rows are shuffle-immune. gh-hud PR #423 gave commentRulesFor (Explain's comment listing) the Fits && Covers filter commentChoices had always carried; TestCommentRulesExplained then pinned fullsend-ai/fullsend (all six commands cover) and acme/app (none cover). Both rows pass under a regression that hoists an any-cover check or pairs a command with another command's scope, mis-listing commands on partially-covered repos. The discriminating row (fullsend-ai/agents: org-scoped fs-* in, repo-scoped ok-to-test out) already exists for the sibling filter in TestCommentChoicesScopeAndOrder, and the dispatch fixture holds the probe. Degenerate inputs need the same scrutiny before deleting their handling: checkComments warns but KEEPS a [comments.x] table with no orgs/repos (internal/config/comments.go:112-114; TestCommentsNowhere pins kept-with-warning), so "config load drops such tables" is never a valid unreachability premise — the deleted "it names no orgs or repos, so it goes nowhere" explain detail was live, reachable behavior. Extends the call-site dimension-pinning pattern (learning test-coverage-20261216T141019).
