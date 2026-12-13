# Contract: Hub API — CaseAction & ExecuteCaseAction

Source: `proto/ghhud/v1/hub.proto` (regenerates
`internal/api/gen/` + `macos/Sources/GHHudKit/Gen` +
`android/core/src/main/gen` via `make proto`).

## Message: CaseAction

```proto
enum CaseActionKind {
  CASE_ACTION_KIND_UNSPECIFIED = 0;
  CASE_ACTION_KIND_RERUN_WORKFLOW = 1;
  CASE_ACTION_KIND_RERUN_CHECK = 2;
  CASE_ACTION_KIND_REINSPECT = 3;
  CASE_ACTION_KIND_POST_COMMENT = 4;
  CASE_ACTION_KIND_NOOP_PUSH = 5;
  CASE_ACTION_KIND_DISPATCH = 6;
}

message CaseAction {
  CaseActionKind kind = 1;
  string label = 2;
  string repo = 3;
  repeated int64 pr_numbers = 4;
  int64 run_id = 5;
  string job_name = 6;
  string comment = 7;
  string branch = 8;
  string check = 9;
}
```

- `kind` MUST NOT be `UNSPECIFIED` on the wire.
- Field numbers 1..9 are frozen once merged.
  Additions use new field numbers only.

## Message: Decision augmentation

```proto
message Decision {
  string case_id = 1;
  string kind = 2;
  int64 fix_pr = 3;
  string summary = 4;
  repeated string options = 5;
  string by = 6;
  CaseFacts facts = 7;
  google.protobuf.Timestamp decided = 8;
  repeated ReviewReply replies = 9;
  string command = 10;
  repeated CaseAction actions = 11; // NEW
}
```

Backward-compat: absent `actions` decodes as empty.

## RPC: ExecuteCaseAction

```proto
rpc ExecuteCaseAction(ExecuteCaseActionRequest)
    returns (ExecuteCaseActionResponse);

message ExecuteCaseActionRequest {
  string case_id = 1;
  int32 action_index = 2;
}

message ExecuteCaseActionResponse {
  string result = 1; // human-readable
  string status = 2; // ok | pending_undo | superseded | error
}
```

### Behavior

- Caller authorization: only the authenticated
  owner, verified through the Hub's existing
  single-owner trust boundary (tailnet identity or
  equivalent), may invoke this RPC; all other
  callers → `PERMISSION_DENIED`. Every accepted
  execution is attributed (caller, case, action
  kind, target) in the execution audit log.
- Validates `case_id` against the FR-006 input
  bounds (non-empty, at most 512 characters, no
  control characters or newlines; failing payloads →
  `INVALID_ARGUMENT` with sanitized detail, before
  any lookup or audit write), then that `case_id`
  exists in `Snapshot.cases` (or current
  `decisions.json`) and `action_index` is in range
  of `decision.actions` at call time. Mismatch →
  `OUT_OF_RANGE` with detail.
- Validates `Decision` is still live via
  `CaseFacts.equal` (superseded → `FAILED_PRECONDITION`
  with `"the case changed since the supervisor looked"`).
- Routes `rerun_workflow` →
  `POST /actions/runs/{run_id}/rerun`,
  `rerun_check` → suite re-run,
  `post_comment` → comments endpoint,
  `noop_push` → empty-commit push (branch
  validated against the case's live PR head
  branches),
  `dispatch` → agent dispatch,
  `reinspect` → reinspect flow.
- `noop_push` / `dispatch` return `pending_undo`
  immediately and defer side effect ~5 s. At timer
  fire the Hub re-validates liveness (decision live
  per `CaseFacts.equal`; `noop_push` branch still
  the live PR head); failed re-validation suppresses
  the side effect and records `status: "superseded"`
  (FR-010).
- GitHub errors map:
  404 → `NOT_FOUND`, 403 → `PERMISSION_DENIED`,
  429 → `RESOURCE_EXHAUSTED` (all with human-readable
  `result`). Transport failures beyond the mapped
  set — 5xx, timeout, malformed body — return
  `status: "error"` with a sanitized result that
  carries the FR-017 generic retry hint (the failed
  action's kind plus a re-tap suggestion, never raw
  error bodies) and do not hang a pending undo-window
  timer (FR-017).
- A second request for the same `case_id`+
  `action_index` while an execution or undo window
  is in flight → `FAILED_PRECONDITION` with an
  "already in flight" detail; the rejected attempt
  is audit-logged (FR-019).

## RPC: CancelPendingAction

```proto
rpc CancelPendingAction(CancelPendingActionRequest)
    returns (CancelPendingActionResponse);

message CancelPendingActionRequest {
  string case_id = 1;
  int32 action_index = 2;
}
message CancelPendingActionResponse {
  string result = 1;
  string status = 2; // cancelled | error
}
```

Cancellation shape: the dedicated
`CancelPendingAction` RPC above is the single
cancellation mechanism; `ExecuteCaseAction` does not
accept a cancel flag. The undo window remains
Hub-side.

Authorization: identical to `ExecuteCaseAction`
(FR-018 owner-only trust boundary). Accepted
cancellations are attributed in the execution audit
log.

## Snapshot exposure

`Snapshot.cases[].decision.actions` is already
exposed via `GetSnapshot` / `Subscribe`. No new
top-level field is needed.
