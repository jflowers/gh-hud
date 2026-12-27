# Tasks

## 1. Config

- [ ] 1.1 Decode `[dispatch.issue_batch]` (label, auto, orgs, repos, exclude_repos, max_issues, max_per_repo_per_day, max_per_day, min_severity, exclude_reviewers, skip_cooldown) with defaults; reject unknown keys (internal/config/config.go)
- [ ] 1.2 Fetch issues carrying the batch label through the existing label search (internal/model/fetch.go)

## 2. Selection

- [ ] 2.1 Parse the hidden finding marker from an issue body against the D3 schema (exact field order, severity vocabulary, value grammar); absent or malformed means unmarked (internal/dispatch)
- [ ] 2.2 Candidate rules: label, coverage, human-gate and hold, filters, skip cooldown, loop guard (FR-001, FR-002, FR-007, FR-008)
- [ ] 2.3 Grouping and batch size (FR-003)
- [ ] 2.4 Caps from state.json over a rolling 24 hours, one running batch and no open batch PR per repo (FR-004)

## 3. Dispatch

- [ ] 3.1 Add `TaskIssueBatch`; let `leanFor` accept it; auto-start it only when `auto` is true, and offer it by hand per repo (FR-005)
- [ ] 3.2 Add `internal/lean/prompts/issue-batch.md` and fill it from the batch: interpolate only issue numbers and URLs, fence titles as data, truncate to a fixed length, reject control characters
- [ ] 3.3 Extend the run result with `closed` and `skipped`; judge the PR body against it (FR-006)

## 4. Records

- [ ] 4.1 Add `Batch` and `Skipped` to `Record`; carry them through proto, convert.go and a round-trip test; run `make proto` (FR-009)
- [ ] 4.2 Require the `lean-batch` marker in the PR body; check it passes `nameguard`

## 5. Docs and checks

- [ ] 5.1 README: the batch task, its config and the pilot
- [ ] 5.2 CHANGELOG `[Unreleased]` entry
- [ ] 5.3 `make ci` passes; coverage floor unchanged

## Coverage strategy

Unit tests pin each requirement's scenarios in internal/dispatch
(selection, caps, judging, records) and internal/config (decode and
defaults). Prompt filling and the run-result parser get table tests
with the existing lean fixtures. No test calls GitHub or a model.

## Workflow follow-up

- Toolkit repo change: `file_feedback_issue` adds the label
  (opt-in) and the hidden finding marker; field-outcomes reports
  fixed-later by `lean-batch` PRs.
- After two weeks of the pilot, judge it against the success
  criteria in design.md before widening the repo list.
