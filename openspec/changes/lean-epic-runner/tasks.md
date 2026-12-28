# Tasks

## 1. Config

- [x] 1.1 Add `[pipelines.<name>]` (`config.Pipeline`, `Runner(step)` defaulting to `"agent"`) and `[epics] pipeline` by org (internal/config) (FR-001, FR-002)
- [x] 1.2 Load warnings: unknown step or runner, `review` not `"agent"`, `"fullsend"` on a PR step, an agent that doesn't take its step, an unknown pipeline name, an org in both `runner` and `pipeline` (FR-001)
- [x] 1.3 `[epics] runner` resolves to the implied pipeline `{ issue = <runner> }` (design D2) (FR-002)

## 2. Resolving

- [x] 2.1 `d.pipelineFor(epic, it)`: the one resolver; `pieceRunner` and `fullsendOwnsPR` go through it (design D2, D8)
- [x] 2.2 Find a piece's PR: an open PR that is an approved epic node's `PR` in the same repo (design D3) (FR-003)

## 3. Context

- [x] 3.1 Add `pieceContext(e, n)` with a size cap; rebuild `fullsendContext` and `piecePlan` on it; their tests pass unchanged (design D4) (FR-004)
- [x] 3.2 Test the lean note against `nameguard.Check` (FR-004)

## 4. Starting steps

- [x] 4.1 `startEpicPiece` starts `issue@<name>` when the pipeline names an agent, with the note per placement and no plan file (FR-004, FR-005)
- [x] 4.2 The auto pass starts a piece's PR step as `<task>@<name>` when its pipeline names an agent (design D7, D10) (FR-007, FR-010)
- [x] 4.3 Unavailable runner: error naming step, runner and reason; row needs you; no fallback (design D5) (FR-006)

## 5. Alert

- [x] 5.1 `AlertRunnerUnavailable`, once per item, step and reason; `ALERT_TYPE_RUNNER_UNAVAILABLE = 11` in `hub.proto`, convert, round trip, `make proto` (FR-006)
- [x] 5.2 Test that busy machines wait without an alert (FR-006)

## 6. Counting and review

- [x] 6.1 Tests that lean runs count toward `max_runs`, `max_active` and the run budget (design D6) (FR-008)
- [x] 6.2 `pieceBrief` frames a lean run; the verdict is copied to the run's Record (FR-009, FR-011)

## 7. The auto pass

- [x] 7.1 Keep `TestAutoPlan_NeverLean` as is; add `TestAutoPlan_LeanOnlyThroughPipelines` (design D7) (FR-007)

## 8. Records

- [x] 8.1 `Epic`, `Pipeline`, `Prompt`, `PieceVerdict`, `PieceVerdictWhy` on `Record`; proto fields, `convert.go`, round trip with non-zero values, `make proto`, `make proto-breaking` (design D9) (FR-011)

## 9. Docs and checks

- [x] 9.1 README: pipelines, `[epics] pipeline`, the alert; replace "Epics and auto-dispatch stay on opencode"; CHANGELOG `[Unreleased]`
- [x] 9.2 PLAN-lean-agents.md: coverage rows for the new paths
- [x] 9.3 `make ci`, `make mac-check`, `make android`
