# Design

## Context

- Lean runs (internal/dispatch/lean.go) run Claude Code headless for
  `issue@claude`: one issue, prompt `internal/lean/prompts/issue.md`,
  judged by `lean.Judge` plus a check that the named PR is the
  operator's and was updated after the run started. `AutoDispatch`
  only starts base tasks, so lean runs are manual today.
- `[[dispatch.issue.by_label]]` (`LabelRule`, config.go) already
  fetches labelled issues whether or not they are assigned
  (`labelSearches`, fetch.go); the weekly dewey-distill issue is the
  precedent for a label-triggered flow.
- Feedback triage files issues with `file_feedback_issue`
  (`.opencode/lib/feedback-replies.ts`) as free text with no label;
  the PR link lives only in the agent's local cache. gh-hud cannot
  recognise a council-filed issue today.
- There is no per-day or per-repo dispatch cap; slots
  (`max_concurrent`), cooldowns and `max_rounds` are the limits.

## Goals

- Turn opted-in filed issues into a few reviewable PRs a day, not a
  PR per issue.
- Keep every run inside caps a person sets, and stop the loop from
  feeding itself.
- Make the pilot measurable from the telemetry store.

## Non-Goals

- Triage of hand-written issues, or `/uf.triage-issue` dispatch.
- Changing `issue@claude` or making it auto-dispatch.
- Writing labels or closing issues from gh-hud.

## Decisions

### D1: A new lean task, not a mode of `issue@claude`

`issue-batch` is a new `Task` whose only runner is the lean agent
(`issue-batch@claude`). `leanFor` accepts it alongside `TaskIssue`.
A separate task keeps its prompt, judge, caps and records apart, so
the single-issue path is untouched and the two can be compared.

### D2: Opt-in by label, read through the existing label search

`[dispatch.issue_batch]` names the label (default `council-batch`).
Only open issues carrying it, in repos both `[agents.claude]` and
the task's `orgs`/`repos` cover, are candidates. An issue carrying
the human-gate or hold label is never a candidate. A person adding
the label by hand opts that issue in whatever filed it.

### D3: Filters read a finding marker when one is present

Issues filed by triage will carry a hidden marker naming the
finding's PR, severity, reviewer and file (added at filing time,
see Migration Plan). The marker is a single HTML comment on its own
line, `<!-- council-finding: v1 pr=<N> severity=<S> reviewer=<L>
file=<P> -->`, with the fields in that order: `pr` is the finding
PR's number, `severity` is one of CRITICAL, HIGH, MEDIUM or LOW,
`reviewer` is the reviewer's bare login, and `file` is a
repo-relative POSIX path without spaces. A marker is well-formed
only when the comment carries exactly these four fields with
version `v1` and every value matching its grammar. The hub parses
and validates against this schema, and the toolkit change that
writes the marker (Migration Plan) implements the same schema, so
this change's artifacts are the contract's only definition. Config
sets `min_severity` (default MEDIUM) and `exclude_reviewers`
(default divisor-testing and divisor-gaze-testing, whose findings
are acted on ~21% of the time). Filters apply only to marked
issues; an unmarked labelled issue was opted in by a person and
passes.

### D4: Grouping

Per repo, candidates are grouped by the marker's file, then its
directory; unmarked issues form their own group. A batch takes the
oldest group first, up to `max_issues` (default 5), topping up from
the next group in the same directory only.

### D5: Caps

`max_per_repo_per_day` (default 1) and `max_per_day` (default 3)
batches, counted from state.json records over a rolling 24 hours,
plus the existing hub and machine slots. One batch per repo runs at
a time. A repo with an open batch PR from this task gets no new
batch until that PR merges or closes.

### D6: Prompt and result

`internal/lean/prompts/issue-batch.md` lists the batch's issues.
Titles are untrusted text from GitHub: the prompt filler
interpolates only the issue number and URL as identifiers, emits
each title inside a quoted block the prompt marks as data and never
as instructions, truncates it to a fixed length, and rejects
control characters before it fills the template. The agent works on
one new branch, fixes what it can, opens one PR whose body has a
`Closes #N` line per fixed issue and a `Skipped` list with a reason
per skipped issue, and ends with `run-result: {"status": "done",
"pr": N, "closed": [...], "skipped": [...]}`. It writes no spec
files.

### D7: Judging

A batch run is OK when `lean.Judge` passes, the PR is the
operator's, open or merged, updated after the run started, and its
body closes at least one batch issue. `closed` and `skipped` MUST
match the PR body; a mismatch fails the run. The judge reads the
`run-result:` line only from the run's own transcript tail, never
from issue text, and trusts only tool-observed values: the PR
number and the `Closes #N` lines read back from the GitHub API.

### D8: Skips and retries

A skipped issue is not batched again for `skip_cooldown` (default
7 days); after two skips it is left for a person and surfaced as
needs-you on its issue row. A failed run backs off like other auto
tasks (`autoRetryFirst`/`autoRetryMax`).

### D9: Loop guard

An issue whose marker names a PR that a batch run opened is not a
candidate unless a person re-applies the label after the issue was
filed (the label event is newer than the issue). This keeps fix-PR
findings from becoming the next batch on their own.

### D10: Records and the measurement marker

The `Record` gains `Batch []int` (issue numbers) and `Skipped
[]int`. The PR body ends with a hidden marker
`<!-- lean-batch: <record id> -->` that names no tool, so PRs into
orgs where gh-hud must not be named pass `nameguard`. field-outcomes
already records each issue's `closing_pr`; with the marker it can
split fixed-later by batch PRs.

## Risks / Trade-offs

- **Low-value fixes cost review time.** The severity and reviewer
  filters and the daily caps bound it; the pilot measures it.
- **Unmarked issues bypass filters.** Intended: a person chose
  them. Until filing adds the marker, every candidate is hand-opted.
- **Large batches are hard to review.** `max_issues` defaults to 5
  and grouping keeps a batch to one area of the code.
- **GitHub budget.** Candidate search reuses the label search;
  batch selection runs once per refresh per repo, not per issue.

## Migration Plan

1. Ship this change with `[dispatch.issue_batch] auto = false`; turn
   it on for gh-hud and get-out only.
2. In the toolkit repo (separate change, no gh-hud naming): have
   `file_feedback_issue` add the label (configurable, off by
   default) and the hidden finding marker; have field-outcomes
   report fixed-later by `lean-batch` PRs.
3. Pilot two weeks, then judge against the success criteria:
   - at least 60% of batch PRs merged;
   - new issues per issue closed by batch PRs below 0.5 (about
     0.46 today across all fix PRs);
   - open labelled issues in the pilot repos shrinking week over
     week.
4. Rollback: set `auto = false`; records and markers are inert.
