---
topic: api-rate-budget
tier: draft
compiled_at: 2026-12-29T15:46:22Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - api-rate-budget-20261216T135736-jay-flowers
  - api-rate-budget-20261218T214204-jay-flowers
  - api-rate-budget-20261218T221006-jay-flowers
  - api-rate-budget-20261218T230706-jay-flowers
  - api-rate-budget-20261218T230707-jay-flowers
  - gh-api-escaping-20261226T221627-jay-flowers
  - github-api-20261220T204220-jay-flowers
  - github-search-20261228T173326-jay-flowers
  - rate-limits-20261224T231828-jay-flowers
---

# api-rate-budget

## Budget per-refresh reads

In gh-hud, `FetchAll` runs every `RefreshSecs` (120 seconds by default) against a GitHub GraphQL budget of 5,000 points per hour for a user token, so guard per-PR conversation reads rather than repeating them on every refresh. [api-rate-budget-20261216T135736-jay-flowers]

A `comments(last:30)` plus `reviews(last:30)` read can return roughly 50–150 nodes for an agent-heavy PR and was estimated to cost 50–100 times as much as a search result row; a 15-PR search page was estimated at roughly 17 points. [api-rate-budget-20261216T135736-jay-flowers]

Adding `reviewRequests(first:30)` and `timelineItems(last:30)` to the batched ask query roughly doubled the per-PR score across the read pipeline, making change detection more important than tuning any one query. [api-rate-budget-20261218T214204-jay-flowers] For connections only some PRs need, use a conditional second-stage fetch: `olderThreads` is fetched only when `HasPreviousPage` is true. [api-rate-budget-20261216T135736-jay-flowers, api-rate-budget-20261218T214204-jay-flowers] Other in-repo examples are the one-hour `repoRole` TTL and the dispatcher's once-per-head skip for `readFullsendReviews`. [api-rate-budget-20261216T135736-jay-flowers]

Use `user-review-requested:@me` for Review when it should show only PRs that request the authenticated user by name. [github-search-20261228T173326-jay-flowers] The broader `review-requested:@me` also matches requests for the user's teams and can fill pages with team requests when CODEOWNERS adds a team to most PRs. [github-search-20261228T173326-jay-flowers]

## Cache the result, not just the decision to skip

Key the `askRead` cache by PR URL, and store the last evaluated `UpdatedAt` and `headRefOid` with the computed `ReviewAsk` or a confirmed absence of an ask. [api-rate-budget-20261218T221006-jay-flowers, api-rate-budget-20261218T230706-jay-flowers] Re-read when either value changes: a new mention, comment, or review can bump `UpdatedAt` without moving the head. [api-rate-budget-20261216T135736-jay-flowers, api-rate-budget-20261218T230707-jay-flowers]

When both values are unchanged, replay the cached result without making the expensive read. [api-rate-budget-20261218T221006-jay-flowers] `FetchAll` rebuilds its asks map from scratch on every refresh, so merely skipping the read drops a standing ask from the Queue on the second refresh even though the PR still matches the cheap search. [api-rate-budget-20261218T221006-jay-flowers]

## Preserve validation expiry

Replaying a cached ask also replays the validation behind it: `askRead` does not rerun `repoRole`, so an unchanged PR can retain the asker's role for up to the default 48-hour queue window even though the README documents a one-hour `roleTTL`. [api-rate-budget-20261218T230706-jay-flowers] Give cached results their own TTL to preserve the documented bound, or update the documentation to reflect the longer trust window. [api-rate-budget-20261218T230706-jay-flowers]

## Test the cache contract

- **Unchanged PR with a standing ask:** The second evaluation still reports the ask and makes zero downstream calls. [api-rate-budget-20261218T221006-jay-flowers, api-rate-budget-20261218T230707-jay-flowers]
- **Only `UpdatedAt` changes:** Re-read even though the head is unchanged; this is the common case for comment- and review-driven features. [api-rate-budget-20261218T221006-jay-flowers, api-rate-budget-20261218T230707-jay-flowers]
- **Only `headRefOid` changes:** Re-read even though `UpdatedAt` is unchanged. [api-rate-budget-20261218T221006-jay-flowers, api-rate-budget-20261218T230707-jay-flowers]
- **A dependency lookup fails:** Do not cache the failure as an absent ask; the next evaluation must retry. [api-rate-budget-20261218T221006-jay-flowers, api-rate-budget-20261218T230707-jay-flowers]

`TestFetchReviewAsks_SkipsUnchangedPRs` covers unchanged replay and head-only invalidation, but not `UpdatedAt`-only invalidation. [api-rate-budget-20261218T221006-jay-flowers, api-rate-budget-20261218T230707-jay-flowers] Use `scriptGh`, which fails on unscripted calls, and assert call counts explicitly to prove both that a cache hit avoids the read and that a failed lookup is retried; `TestRepoRole_CachesForTheTTL` shows the `len(s.calls)` assertion pattern. [api-rate-budget-20261218T221006-jay-flowers, api-rate-budget-20261218T230707-jay-flowers]

## Treat short secondary-limit retries as probes

GitHub's secondary rate limits ask for `Retry-After` windows of tens of seconds to a minute, so a single retry after 1s to fit an RPC deadline will almost always hit the limit again and spends one more request per affected call, multiplied by concurrent fan-out. [rate-limits-20261224T231828-jay-flowers] The `gh` CLI error text does not expose the `Retry-After` header, so describe the behavior as an attributable failure plus a cheap probe retry, not as waiting out the limit. [rate-limits-20261224T231828-jay-flowers] In gh-hud PR #887 (release-planning FR-007), the sentinel that identifies the secondary limit is the main value; the retry is secondary. [rate-limits-20261224T231828-jay-flowers]

## Detect incomplete compare results

GitHub's compare endpoint, `repos/{owner}/{repo}/compare/{base}...{head}`, reports the full count in `ahead_by` but caps the `commits` array at 250 entries. [github-api-20261220T204220-jay-flowers] When `ahead_by > len(commits)`, treat array-derived tallies as lower bounds and don't present the oldest-commit date or tag derivation as complete. [github-api-20261220T204220-jay-flowers] Skip count-based gates that depend on the truncated array, and flag the truncation in downstream release briefs. [github-api-20261220T204220-jay-flowers]

## Escape REST ref names at interpolation

In `gh api` v2.105.0, the REST path argument is not re-encoded: a read-only GET of `repos/jflowers/gh-hud/git/refs/heads/opsx%2Flean-verify-process-identity` and its literal-slash form both returned 200 with the same ref and SHA (`8013769c`), and `GH_DEBUG=api` showed `%2F` on the wire, not `%252F`. [gh-api-escaping-20261226T221627-jay-flowers] GitHub decodes `%2F` before routing `git/refs` paths and looks up the decoded value as one ref name: the encoded dot-segment probe `opsx%2F..%2Fmain` returned 404 rather than resolving to `heads/main`, which returned 200. [gh-api-escaping-20261226T221627-jay-flowers]

Use `url.PathEscape` at the interpolation boundary: `gh.Client`'s REST and Delete methods pass the path as a single exec argument with no shell. [gh-api-escaping-20261226T221627-jay-flowers] Only GET was verified live; DELETE was not tested because deleting a real ref is destructive. [gh-api-escaping-20261226T221627-jay-flowers] The releases package's existing escaped paths do not provide evidence for `%2F` handling: compare uses the default branch (`plan.go:234`), tags pass the `semverTag` regex, and commits are SHAs. [gh-api-escaping-20261226T221627-jay-flowers] The same escaping behavior is expected for the `ForceRef` follow-up (design D4), which still interpolates the branch unescaped. [gh-api-escaping-20261226T221627-jay-flowers]

## Open Conflicts

- One account estimates GitHub GraphQL cost at roughly one point per returned node. [api-rate-budget-20261216T135736-jay-flowers]
- Another account says GitHub scores connections before execution from their declared `first` and `last` page sizes, so a connection contributes to the score even when it returns nothing. [api-rate-budget-20261218T214204-jay-flowers]
