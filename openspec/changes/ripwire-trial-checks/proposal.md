# Proposal

## Why

The ripwire trial (#626) adopts ripwire's workflow text only if it cuts
median tokens "with ok and findings rates no worse". Neither rate can be
read from what runs record today:

- **ok** is a run that exited 0 with nothing left behind. For review runs
  that already means a review was posted (reviewposted.go). For feedback
  and issue runs it says nothing about the work: every finished trial run
  so far counts as ok in both arms, so the check can't tell them apart.
- **findings** isn't recorded at all.

## What Changes

- **Review runs in the trial record what they posted:** the review's
  verdict and its inline comment count (the findings). It comes from the
  query reviewposted.go already makes, with one more field, so it costs no
  extra GitHub call.
- **Feedback and issue runs in the trial record what became of the work:**
  the PR, whether it was merged or closed (or still open after 14 days),
  and how many more feedback rounds it took. An hourly pass settles them
  with the batched query epics already use (fetchFacts).
- **The check is exposed** as `trial` on a run in the API, so `hud_run`
  and the apps can show it.

Not in scope: changing the decision rule itself, or any run outside the
trial (the checks are recorded only when a run has an arm).
