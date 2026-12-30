# Contract: Hub API — Objection window exits (additive)

**Proto**: `proto/ghhud/v1/hub.proto` — additive only (FR-024): two new
procedures, no existing field or message repurposed. A hub built before
this answers Unimplemented; older clients never see the procedures.

## RPCs

```proto
rpc ApproveObjectionWindow(ApproveObjectionWindowRequest) returns (ApproveObjectionWindowResponse);
rpc ObjectObjectionWindow(ObjectObjectionWindowRequest) returns (ObjectObjectionWindowResponse);
```

Approve applies the plan an open window holds at once; object closes the
window without applying (FR-012). Both are owner-only: the listeners'
agent-token partition refuses them (agentDenied), and the handlers gate
again on the verified caller (requireOwnerFor) — the agent that read the
hub can never settle a window, whatever the partition already said
(FR-009's rule), and a caller no listener vouched for is denied too.

## Messages

```proto
message ApproveObjectionWindowRequest {
  string id = 1; // the window's id: epicPlan|<repo>|<planHash>
}

message ApproveObjectionWindowResponse {}

message ObjectObjectionWindowRequest {
  string id = 1; // the window's id: epicPlan|<repo>|<planHash>
}

message ObjectObjectionWindowResponse {}
```

## Codes

| Guard | Code |
|---|---|
| malformed window id (dispatch.ErrBadWindowID) | INVALID_ARGUMENT |
| unknown window (dispatch.ErrUnknownWindow) | NOT_FOUND |
| window past its exits — elapsed, approved, objected (dispatch.ErrWindowNotOpen) | FAILED_PRECONDITION |
| the apply's own refusal (a plan that changed, an epic gone stale, a spent budget) | UNKNOWN — the hub's message, shown, not branched on |
| agent token, or no caller a listener verified | PERMISSION_DENIED |

First act wins: a window already settled answers its state, never a
second act.

## Attribution

The handler's gate vouches the caller; the hub hands it to the dispatcher
(Caller, defaulting to CallerLocal for a call from inside the hub's own
process), and it lands in the window's `decision` record:
`approve by <caller> at <RFC3339 UTC>` (data-model.md
ObjectionWindow.decision).

## Settlement

The approved apply records a 258 decision-log entry through the capture
every delegated apply lands in: SettledBy=council, Settlement=applied,
the case `epic_plan|<repo>|<planHash>` (the window's plan under the
delegated kind — the camelCase window id stays the CLI's handle alone),
Applied carrying a decision of kind `epic_plan`. An object records
nothing in the log: the window's own decision field is the whole record
(T034).
