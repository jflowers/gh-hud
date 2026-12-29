# Tasks

## 1. Config

- [x] 1.1 Decode `[supervisor.council]` and
  `[[supervisor.council.reviewers]]` in
  `internal/config/config.go` with defaults for
  `timeout_secs` (30) and `min_reviewers` (2), clamping
  `min_reviewers` below 2 to 2 and falling back
  out-of-range `timeout_secs` to the default, each with a
  load warning, and verify `go test -race -count=1
  ./internal/config -run TestLoadSupervisorCouncil` passes
- [x] 1.2 Validate each reviewer in
  `internal/config/config.go` (model shape via shared
  validator, lens `evidence`|`process`, non-empty model),
  warn and drop invalid entries without failing the load,
  and verify with `go test -race -count=1
  ./internal/config -run TestSupervisorCouncil` covering
  valid, unknown lens, invalid model, and missing model
- [x] 1.3 Enforce vendor diversity at config load in
  `internal/config/config.go` (vendor is the model string
  prefix before the first `/`; at least one reviewer
  vendor differs from the supervisor's kind model, and a
  missing or unparseable supervisor model fails the
  check) and add a runtime check that escalates when
  diversity fails, verified by `go test -race -count=1
  ./internal/config -run TestSupervisorCouncil`

## 2. Council core (pure verdict and prompts)

- [x] 2.1 Create `internal/dispatch/supervisor_council.go`
  with `councilVerdict` pure function (FR-006, FR-007):
  unanimous -> `agreed`, any dissent/timeout/invalid/too
  few -> `escalate` with a one-line summary the hub
  sanitizes (strip newlines and control characters,
  redact secret-shaped values, truncate to the ceiling),
  and verify `go test -race -count=1 ./internal/dispatch
  -run TestCouncilVerdict` covers agreement, dissent,
  timeout, invalid, too few, and summary sanitization
- [x] 2.2 Add blinded prompt builders in
  `internal/dispatch/supervisor_council.go` (FR-002):
  choice kinds get facts+options, epic kind gets plan
  without reasoning, every GitHub-derived field validated
  and bounded (length ceiling, control characters
  stripped, embedded as data), shared context built once
  and copied verbatim, supervisor answer never included,
  and verify `go test -race -count=1 ./internal/dispatch
  -run TestCouncilBlinding` asserts the supervisor choice
  string and reasoning are absent from each reviewer
  prompt, an injection-shaped fact is bounded, and shared
  fields are identical across prompts
- [x] 2.3 Add per-lens instructions in
  `internal/dispatch/supervisor_council.go` (FR-003,
  FR-004): Evidence lens text and Process lens text (5
  checks), one lens per reviewer, and verify
  `go test -race -count=1 ./internal/dispatch -run
  TestCouncilLensIsolation` asserts each prompt contains
  exactly one lens and not the other
- [x] 2.4 Add structured reply parsing in
  `internal/dispatch/supervisor_council.go` (FR-005):
  JSON `choice`/`reason`/`evidence`, validate choice in
  options, reason <=500, enforce the reply size cap and
  evidence locator shape/count/length bounds, and verify
  `go test -race -count=1 ./internal/dispatch -run
  TestCouncilReplyParse` covers valid, missing field,
  unknown choice, bad JSON, and oversized reply

## 3. Convene and fail-closed wiring

- [x] 3.1 Add `conveneCouncil` in
  `internal/dispatch/supervisor_council.go` (FR-001):
  check delegable kind (a missing delegable-allowlist
  means no delegable kinds, fail-closed no-op), check at
  least two reviewers and vendor diversity, fan out in
  parallel with `timeout_secs` through the existing
  harness so credentials never reach council code,
  collect replies, call `councilVerdict`, and verify
  `go test -race -count=1 ./internal/dispatch -run
  TestConveneCouncil` covers delegable, non-delegable,
  and same-vendor escalate
- [x] 3.2 Wire council after proposal in
  `internal/dispatch/supervisor_run.go` (FR-001, FR-006):
  call `conveneCouncil` only for delegable kinds, map
  `agreed` to the apply path only while act mode is
  enabled (otherwise wait for the owner), map `escalate`
  to owner wait with the sanitized one-line summary,
  persist the verdict as an additive, optional
  `council_verdict` field whose absence still loads, and
  verify `go test -race -count=1 ./internal/dispatch -run
  TestSupervisorWithCouncil` covers unanimous agreement,
  agreement without act mode waiting, and dissent
  escalation
- [x] 3.3 Handle timeout and invalid output as fail-closed
  in `internal/dispatch/supervisor_council.go` (FR-006,
  FR-008): context timeout per reviewer, invalid JSON ->
  failed reviewer, and verify `go test -race -count=1
  ./internal/dispatch -run TestCouncilTimeout` and
  `TestCouncilInvalidOutput` both assert `escalate`

## 4. Fixtures, docs, and final checks

- [x] 4.1 Add fixtures `internal/dispatch/testdata/council/
  wrong_fix_same_name.json` and
  `threshold_as_fix.json` (FR-009) and verify
  `go test -race -count=1 ./internal/dispatch -run
  TestCouncilFixtures` loads both and asserts a dissent
  path for each
- [x] 4.2 Add unit tests for all verdict paths in
  `internal/dispatch/supervisor_council_test.go`
  (agreement, dissent, timeout, invalid output, too few
  reviewers) and verify `go test -race -count=1
  ./internal/dispatch -run TestCouncil` passes and the
  fixtures are exercised
- [x] 4.3 Add CHANGELOG `[Unreleased]` entry for
  `supervisor-council` and a README section documenting
  `[supervisor.council]` (reviewer table, valid lenses,
  vendor-diversity rule, timeout and reviewer-count
  bounds, fail-closed one-line escalation), and verify
  the entry mentions council convening, blinding,
  lenses, and fail-closed verdict

## Workflow follow-up

- Verify epic jflowers/gh-hud#1029 body was not edited.
- Run `make ci` (tidy, proto-check, lint, test, vuln) and
  confirm coverage floor still passes.
