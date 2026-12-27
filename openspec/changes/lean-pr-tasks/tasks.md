# Tasks

## 1. Config

- [ ] 1.1 Add `Tasks` to `AgentConfig`, default `["issue"]`; refuse unknown values and `review` in `checkAgents` without mutating its input (internal/config/agents.go) (FR-001)
- [ ] 1.2 `leanFor` checks `tasks` instead of "only takes issues"; agree the shape with `council-issue-batches` (design D1)

## 2. Prompts

- [ ] 2.1 Add `prompts/feedback.md`, `ci.md`, `rebase.md`; `lean.Prompt` picks by base task and refuses an unknown one (FR-003)
- [ ] 2.2 Test every prompt against `nameguard.Check` (FR-009)

## 3. Judging

- [ ] 3.1 `lean.Judge` parses `nothing` and the `threads` list (FR-004)
- [ ] 3.2 `readLean`: the PR is the item's own; `done` needs a push that keeps the pre-run head's work (FR-005, FR-006)
- [ ] 3.3 Confirm auto-dispatch never starts a lean PR task (FR-008)
- [ ] 3.4 Test that a lean PR task checks the PR head out (FR-002)

## 4. Feedback-triage artifact

- [ ] 4.1 Fill `pr_number`, `pr_url`, `branch`, `round`, and items' file, line and reviewer; stamp the real write time (the time-based join, design D5)
- [ ] 4.2 Validate `threads` against the PR's review comments (one REST read)
- [ ] 4.3 Render and atomically write the 1.1.0 envelope at the next round; golden test against a toolkit-written file (FR-007, FR-010)
- [ ] 4.4 Match `file_feedback_issue`'s issue body form in the feedback prompt

## 5. Record fields

- [ ] 5.1 Add `Harness`, `Model`, `Result`, `PR`, `EndHead`, `Round`, `DispatchCorrelation` to `Record`; read the correlation id from the newest dispatch artifact for the PR at launch; set them for opencode and lean runs (run-record-harness FR-001, FR-002)
- [ ] 5.2 Fill lean `Usage` from the result event (FR-003)
- [ ] 5.3 Proto fields, `internal/api/convert.go`, round-trip test with non-zero values, `make proto`, `make proto-breaking` (FR-004)

## 6. Docs and checks

- [ ] 6.1 README "Lean agents", CHANGELOG `[Unreleased]`, coverage rows in PLAN-lean-agents.md
- [ ] 6.2 `make ci`, `make mac-check`, `make android`
