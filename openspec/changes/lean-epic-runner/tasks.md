# Tasks

## 1. Config

- [ ] 1.1 `PieceRunner` returns an `[epics] runner` value that names an agent as is; add a check that tells an agent name from `"agent"` and `"fullsend"` (internal/config/config.go) (FR-001)
- [ ] 1.2 `checkRunners` warns about a value that is neither a fixed runner nor a configured agent, and about an agent that doesn't take `issue`; still warnings, not errors (FR-001)

## 2. Context

- [ ] 2.1 Add `pieceContext(e, n)`: epic and phase, do only this issue, the epic-body rule, the retry why and hint, the epic's rules; capped in size (design D2) (FR-002)
- [ ] 2.2 Rebuild `fullsendContext` and `piecePlan` on it; existing tests for both still pass unchanged
- [ ] 2.3 Test the lean note against `nameguard.Check` (FR-002)

## 3. Starting a piece

- [ ] 3.1 `startEpicPiece` branches to `startLeanPiece` when the runner names an agent (design D3) (FR-003)
- [ ] 3.2 `startLeanPiece` refuses with `leanFor`'s reason, keeps the unread-labels refusal, and dispatches `issue@<name>` through `dispatchWith` with the note built per placement (FR-003, FR-004)
- [ ] 3.3 No fallback to opencode: a refused or unplaceable lean piece pauses through `autoFailed` and shows on its row (FR-004)
- [ ] 3.4 Test that a lean piece's prompt carries the epic's rules, the retry hint and the resume note, and that no plan file is written (FR-002)

## 4. Counting and review

- [ ] 4.1 Tests that lean runs count toward `max_runs` ("N runs, still no PR"), `max_active` and the run budget (design D4) (FR-005)
- [ ] 4.2 `pieceBrief` frames a lean run and lists its result and why (design D5) (FR-006)

## 5. The auto pass

- [ ] 5.1 Keep `TestAutoPlan_NeverLean` as is; add `TestAutoPlan_LeanOnlyForEpicPieces` (design D6) (FR-007)
- [ ] 5.2 Test that a lean piece's PR gets the same auto rows as an opencode piece's (design D7) (FR-008)

## 6. Docs and checks

- [ ] 6.1 README: the epics runner table gains the agent value; replace "Epics and auto-dispatch stay on opencode" with what this change allows; CHANGELOG `[Unreleased]`
- [ ] 6.2 PLAN-lean-agents.md: coverage rows for the new paths
- [ ] 6.3 `make ci`
