# Proposal

## Why

Feedback triage files an issue for every review finding it decides
to fix later. The fleet telemetry store's field-outcomes report of
2026-12-27 (4,750 findings on 433 PRs) shows where those issues go:

- Triage chose "file" for 628 of 907 triaged findings, giving 620
  issues. 376 are still open, a median of 9 days old (oldest 46),
  and the pile grows every week.
- The open pile sits in a few repos: gh-hud 141, get-out 82,
  eval-infra 48, unbound-force 44.
- The open pile is mostly low value: 200 LOW, 169 MEDIUM, 7 HIGH.
  HIGH and CRITICAL findings are already fixed inside their PR
  (83% and 100% acted on); triaged LOW and MEDIUM findings are
  acted on about 30% of the time.
- Batching is what has worked: 173 issues were closed by only 62
  PRs, nearly all in two repos that someone swept by hand. gh-hud
  itself has closed 20 of its 161.
- Fix PRs feed the loop, slowly: 36 council-reviewed PRs that
  closed issues produced 209 findings and 46 new issues, very
  roughly one new issue per two closed.

gh-hud can already implement one issue headless (`issue@claude`),
but only when started by hand, one issue per run, with nothing that
recognises a council-filed issue. Re-triaging each issue with the
five-agent `/uf.triage-issue` would repeat a decision triage already
made. What is missing is a capped, opt-in way to hand a lean agent a
batch of related filed issues and measure whether that pays off.

## What Changes

- A new auto-dispatched lean task, `issue-batch@claude`, that takes
  up to N open issues carrying an opt-in label in one repo, grouped
  by the file they name, and opens one PR that closes the ones it
  fixed and reports the ones it skipped.
- Opt-in by label only (default `council-batch`), within the repos
  `[agents.claude]` already allows, and never on issues under the
  human-gate or hold labels.
- Caps: batch size, batches per repo per day, the existing hub and
  machine slots, and a cooldown for issues a batch skipped.
- A loop guard: issues filed from a batch PR's own review are not
  batched automatically.
- Every batch is recorded in state.json with its issues and PR, and
  its PR body carries a neutral marker, so the field-outcomes report
  can measure batches without knowing gh-hud exists.

Out of scope: hand-written issues and `/uf.triage-issue`
auto-dispatch (no outcome data exists for them yet); labelling at
filing time and the field-outcomes batch section, which land in the
toolkit repo (see design, Migration Plan); gh-hud writing labels.

## Capabilities

### New Capabilities

- `lean-issue-batches`: selecting, capping, dispatching, judging and
  recording batched lean implementation of opted-in issues.

### Modified Capabilities

- None tracked. The lean single-issue task (`issue@claude`) keeps
  its manual-only behavior.
