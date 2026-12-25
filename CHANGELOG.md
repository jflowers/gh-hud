# Changelog

Notable changes to gh-hud. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); entries collect
under [Unreleased] until a release tags them.

## [Unreleased]

### Added

- Supervisor case actions (#322). An `escalate` decision can carry `actions`:
  typed, executable steps alongside its prose options. Six kinds run against
  the case's repo — `rerun_workflow`, `rerun_check`, `post_comment`,
  `reinspect`, `noop_push`, `dispatch`. Structural asks (merge, close, branch
  protection, gate rules) have no kind and stay prose. Actions run only for
  the hub's owner — the agent token is refused — and every attempt, taken or
  refused, goes to the hub's execution audit.
- All three surfaces execute them. The TUI's Plan tab shows numbered
  keybinds under the decided case's line, draws an `undo [u]` line while an
  undo window stands, and `u` cancels it. The phone's Plan shows chips under
  the case summary, and a snackbar with an Undo button while a window stands.
  MCP agents read the actions in `hud_cases` and run one with
  `hud_case_action`, or stop it inside its window with `hud_cancel_action`.
  Immediate kinds run at once; `noop_push` and `dispatch` answer
  `pending_undo` and commit only when their undo window — about five seconds
  — closes uncanceled.

  Backward compatibility: `Decision.actions` is an additive, optional
  repeated field (proto3), so older hubs and clients ignore it; clients that
  never render actions behave exactly as before — empty or absent actions
  render the card they always did — and decisions without actions are
  unchanged. The hub API only adds the `ExecuteCaseAction` and
  `CancelPendingAction` RPCs; no existing call changed. `hud_cases` gains an
  `actions` array that old snapshots never carried. The supervisor prompt's
  third answer format (escalate with `actions`) is additive too: decisions
  without actions parse as before.

### Fixed

- After a hub restart, `gh-hud choices`, `gh-hud dispatch`, the menus and
  Explain no longer report every remote machine as unreachable until some
  dispatch fills the reachability cache (#899). The hub's agents poll now
  checks reachability, so a machine that comes back is offered again without
  a dispatch attempt. Until the first check, no machine reads as unreachable.
  A check cut short by its deadline is no longer cached as "all unreachable".
