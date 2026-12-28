# Design

## Review: verdict and findings

reviewposted.go asks GitHub for the PR's last 30 reviews and comments to
decide whether a review run posted anything. The query gains
`comments { totalCount }` on each review. reviewPosted now returns what it
found instead of a bool, preferring, in order:

1. the newest review by me or the bot submitted since the run started;
2. my review standing on the PR's head (uf posts nothing when it would
   repeat it);
3. a plain comment since the run started (verdict `COMMENT`, findings
   unknown).

Whether a run counts as posted is unchanged. Findings are the review's
inline comments: uf.review-pr posts each finding as one, and findings it
writes only in the review body aren't counted. That bias is the same in
both arms.

## Feedback and issue: did the work land

A run's outcome on GitHub is known days later, so it's settled by a pass,
not at finish:

- **Which runs:** trial feedback and issue runs that finished, weren't
  cancelled or moot, and aren't settled yet.
- **Cadence:** at most hourly, one pass at a time, from the hub's auto
  pass in a goroutine of its own (as branch pruning is).
- **Query:** fetchFacts on the runs' refs: batched, aliased GraphQL, about
  one query per pass. An issue's fact carries the PRs that close it.
- **Landed:** a feedback run's PR merged → `merged`, closed → `closed`.
  An issue run's issue closed by a merged PR → `merged` (that PR), closed
  otherwise → `closed`. Still open 14 days after the run → `open`.
  GitHub never answering for 14 days → `unknown`.
- **Rounds:** feedback runs on the same PR that started after this run,
  counted from the hub's own records when it settles (not cancelled, not
  moot). No GitHub call.

A record settles once; its `settled_at` is set then.

## Wire

New `TrialCheck` message, `Run.trial = 43`. Older clients ignore it; a
newer client reading an older hub sees it unset.
