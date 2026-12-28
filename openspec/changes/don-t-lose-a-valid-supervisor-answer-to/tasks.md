# Tasks

## 1. Bare JSON fallback in agent parsing

- [x] 1.1 Add bare-object fallback to `agentJSON` in
  `internal/dispatch/supervisor_run.go` and verify
  `go test -run TestAgentJSON ./internal/dispatch`
  covers fenced-preferred, bare-object, and
  prose-plus-json cases

- [x] 1.2 Add helper `isSingleJSONObject` (or inline
  check) that validates whole trimmed text is one JSON
  object via `json.Valid` + single-decode check in
  `internal/dispatch/supervisor_run.go` and verify unit
  test rejects prose-surrounded and array inputs

- [x] 1.3 Update `lastJSONBlock` docs and `parseProposal`
  path to call fallback only after fenced search fails
  in `internal/dispatch/supervisor_run.go` and verify
  existing `TestParseProposal` still passes

## 2. Clip over-long summary instead of refuse

- [x] 2.1 Add `clipSummary` helper (clip to 300 chars
  with `… [clipped]` marker, return clipped flag) in
  `internal/dispatch/supervisor.go` and verify unit test
  for 301-char input returns clipped string

- [x] 2.2 Change `checkDecision` in
  `internal/dispatch/supervisor.go` to call
  `clipSummary` on `DecideEscalate` summary, mutate
  `dec.Summary` and set `dec.Note` clipping note, and
  verify `go test -run TestCheckDecision` style case
  with 301-char summary now passes

- [x] 2.3 Apply same clipping in
  `releaseAnswer.decision` in
  `internal/dispatch/release_due.go` and verify
  `go test -run TestReleaseAnswer_Decision` no longer
  rejects 301-char summary but keeps other bounds
  rejecting

- [x] 2.4 Verify other validations still refuse:
  invalid tag, >5 options, bad fix_pr in
  `internal/dispatch/supervisor.go` and
  `internal/dispatch/release_due.go` and confirm
  existing tests fail without the change

## 3. Surface both refusals and golden replay

- [x] 3.1 In `askAgent` (`internal/dispatch/supervisor_run.go`)
  keep `firstErr` and `lastErr`, return joined error
  `refused: <first>; retry refused: <last>` on second
  failure, and verify `TestSupervisorRunRetryThenNoAnswer`
  variant shows both messages in `p.Note`

- [x] 3.2 Update `runCase` and `runReleaseCase` note
  construction to carry the joined error (clipped via
  `clip(...,200)` for stage reason, full in `p.Note`) in
  `internal/dispatch/supervisor_run.go` and
  `internal/dispatch/release_due.go` and verify case
  JSON contains both refusal substrings

- [x] 3.3 Add golden replay test
  `TestRelease20261226ReplayGetsV0_8_1` in
  `internal/dispatch/release_due_test.go` (or
  `supervisor_run_test.go`) that feeds the two recorded
  2026-12-26 answers (first: fenced, over-long summary
  for `v0.8.1`; second: bare JSON) through
  `fakeSupervisor`/`releaseAsk` and asserts decision is
  `release v0.8.1` not `NoAnswer`, verified by
  `go test -run TestRelease20261226` passing

- [x] 3.4 Run `make ci` (tidy, proto-check, lint,
  test, vuln) and fix any failures before marking this
  phase done

## 4. Docs and changelog

- [x] 4.1 Add `[Unreleased]` entry to `CHANGELOG.md`
  describing bare-JSON acceptance, clipping, and dual
  refusal surfacing, and verify `CHANGELOG.md` entry
  exists

## Workflow follow-up

- Push branch and open PR with `Closes #1030` via
  `/uf.finale`.
- Archive the change after review requirements are
  satisfied.
