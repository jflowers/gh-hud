---
topic: supervisor-case-actions
tier: draft
compiled_at: 2026-12-15T14:38:22Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - supervisor-case-actions-20261213T003815-jay-flowers
  - supervisor-case-actions-20261213T003816-jay-flowers
  - supervisor-case-actions-20261213T012432-jay-flowers
  - supervisor-case-actions-20261213T061728-jay-flowers
  - supervisor-case-actions-20261213T085230-jay-flowers
  - supervisor-case-actions-20261213T090602-jay-flowers
  - supervisor-case-actions-20261213T115753-jay-flowers
---

# supervisor-case-actions

## First-tap-wins execution

`ExecuteCaseAction` must claim the `execBusy` entry under `execMu` before validation and retain that per-`case:action` claim through the FR-015 liveness re-check, immediate-tier dispatch, and audit write [supervisor-case-actions-20261213T003815-jay-flowers]. Release the claim only after writing the audit entry so duplicate taps cannot execute twice and taps on different case-action pairs can still proceed concurrently [supervisor-case-actions-20261213T003815-jay-flowers]. Locking only for the existence check leaves a race between liveness validation and GitHub dispatch [supervisor-case-actions-20261213T003815-jay-flowers].

## Error classification and reinspection

Return dedicated sentinels for stable outcomes before calling `classifyGHError`, and reserve the generic retry hint for retryable transport failures such as 5xx responses, timeouts, and malformed bodies [supervisor-case-actions-20261213T003816-jay-flowers]. A `RerunCheck` zero-match result (“no failed job in last N runs”) is not a transport failure; classifying it by HTTP status alone sends the owner into a futile re-tap loop [supervisor-case-actions-20261213T003816-jay-flowers].

The `reinspect` arm of `execImmediate` calls `Dispatcher.Reinspect(ctx, caseID)`, but that method looks up dispatch runs by run ID, not supervisor case ID [supervisor-case-actions-20261213T012432-jay-flowers, supervisor-case-actions-20261213T115753-jay-flowers]. A tap on a freshly opened case therefore returns “run not found,” and because that stable error has no HTTP status, the unmapped-error branch incorrectly tells the owner to tap again [supervisor-case-actions-20261213T012432-jay-flowers, supervisor-case-actions-20261213T115753-jay-flowers]. Decide whether case reinspection should re-read the case’s PRs, as `okResultMessage` suggests, or use the run-reinspection flow; wire a case-level backend or return `ErrNotWired` rather than offering a retry that cannot succeed [supervisor-case-actions-20261213T012432-jay-flowers].

The T014 integration test uses `fakeCaseGitHub` to cover only the three `caseGitHub` kinds: `rerun_workflow`, `rerun_check`, and `post_comment` [supervisor-case-actions-20261213T012432-jay-flowers]. The finished-run-and-machine prerequisite explains why the reinspection success path cannot be tested hermetically with a freshly opened case; it does not excuse leaving the reachable failure path untested [supervisor-case-actions-20261213T012432-jay-flowers, supervisor-case-actions-20261213T115753-jay-flowers]. Scope test exclusions to the exact scenario that cannot be exercised, and pin what a fresh-case tap actually does [supervisor-case-actions-20261213T115753-jay-flowers].

## Lapsed decisions are retained

When `CaseFacts` change, an escalate decision lapses without being removed from `decisions.json`: `applyDecisions` leaves it out of `tp.live`, but `pruneDecisions` removes only decisions that fail `checkDecision` [supervisor-case-actions-20261213T061728-jay-flowers]. A facts change alone does not fail that check; a closed case, unsupported kind, closed or unknown fix PR, or oversized decision can [supervisor-case-actions-20261213T061728-jay-flowers].

For T036 and supersede or undo-window work such as T073, assert that the stage falls back to the bare shared reason, the case reads as undecided, and `d.decisions` retains the old decision with its options unchanged and actions empty [supervisor-case-actions-20261213T061728-jay-flowers]. Do not copy the prune-to-zero expectation from `TestSupervisorLinkFix`: that test removes the decision because the fix PR closed and `checkDecision` fails [supervisor-case-actions-20261213T061728-jay-flowers].

## Structural operations fail closed

FR-008 enforces a closed action allowlist at each layer: `Validate` enumerates the six supported kinds and refuses the rest, `checkDecision` delegates per-action validation, `Tier` maps out-of-set kinds to `TierImmediate` rather than treating them as undoable, and the default arm of `execImmediate` returns `ErrNotWired` without calling a backend [supervisor-case-actions-20261213T085230-jay-flowers].

`TestExecuteCaseAction_StructuralKindRunsNothing` pins the execution default for `merge`, `close`, and `branch_protection` by replacing `d.train.live[caseID].Actions` under `d.mu` on a live inbox-applied escalate while preserving the inbox-stamped `Facts` so the FR-015 re-check passes [supervisor-case-actions-20261213T085230-jay-flowers]. Tap through the public `ExecuteCaseAction` and assert `errors.Is(err, ErrNotWired)`, a nil result, and `nothingRan` on the fake GitHub [supervisor-case-actions-20261213T085230-jay-flowers]. At intake and tier mapping, the existing `merge` tests already exercise the shared rejection and fallback paths, so duplicating those tests for `close` and `branch_protection` adds no distinct coverage [supervisor-case-actions-20261213T085230-jay-flowers].

## Options do not create action affordances

The TUI did not render `Decision.Options` at pre-#322 HEAD `c9a8327` and still did not render them in the #322 tree; a decided escalate case shows a one-line `escalated:` status with whitespace collapsed in `d.Summary`, plus a dim proposal-summary line [supervisor-case-actions-20261213T090602-jay-flowers]. Spec `001-supervisor-case-actions` documents the pre-existing options-rendering gap in Android `CaseRow`, TUI `caseLines`, and MCP `hud_cases` [supervisor-case-actions-20261213T090602-jay-flowers].

TUI keybind rendering and lookup derive exclusively from `Decision.Actions`: `actionKeyLines`, `caseActionForKey`, `actionCaseFor`, and `anyCaseActions` all gate on an empty action list [supervisor-case-actions-20261213T090602-jay-flowers]. `caseActionPRs` supplies the `(#N)` scope suffix from action PRs, while `model.CaseCardScope` keeps the count-only line when no action names a PR [supervisor-case-actions-20261213T090602-jay-flowers]. Android `CaseRow` likewise builds its chips from `c.decision.actionsList` and has no options member, while the macOS GHHudKit `CaseRow` renders the summary only [supervisor-case-actions-20261213T090602-jay-flowers].

For US5 and SC-005, assert that an options-only escalate with structural suggestions draws no `[N]` lines and claims no digit key; do not assert that the options prose is displayed [supervisor-case-actions-20261213T090602-jay-flowers]. `TestPlanCaseCard_OptionsOnlyDecisionDrawsNoKeybinds` pins this boundary: it failed when `actionKeyLines` was temporarily changed to derive entries from `Options` and passed after that change was reverted [supervisor-case-actions-20261213T090602-jay-flowers].
