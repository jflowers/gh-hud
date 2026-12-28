# Contract: Hub API — ListDecisions (additive)

**Proto**: `proto/ghhud/v1/hub.proto` — additive only (existing fields never repurposed).

## RPC

```proto
rpc ListDecisions(ListDecisionsRequest) returns (ListDecisionsResponse);
```

## Messages

```proto
message ListDecisionsRequest {
  string repo = 1;        // optional filter owner/name
  string case_id = 2;     // optional exact Case.id
  google.protobuf.Timestamp since = 3;   // inclusive on decided_at
  google.protobuf.Timestamp until = 4;   // inclusive on decided_at
  string settled_by = 5;  // owner|council|rule
  string outcome = 6;     // unknown|check_passed
  int32 limit = 7;        // 1..1000, default 100
  int32 offset = 8;
}

message DecisionLogEntry {
  string id = 1;
  string case_id = 2;
  string kind = 3;
  string repo = 4;
  string check = 5;
  CaseFacts facts = 6;
  string brief = 7;
  ProposalSnapshot proposal = 8;
  repeated Opinion opinions = 9;
  string settled_by = 10;
  string settlement = 11;
  Decision applied = 12; // nil when nothing applied
  repeated string run_ids = 13;
  string outcome = 14;   // unknown|check_passed
  google.protobuf.Timestamp decided_at = 15;
  google.protobuf.Timestamp observed_at = 16;
}

message ProposalSnapshot {
  string id = 1;
  string summary = 2;
  repeated string options = 3;
  repeated CaseAction actions = 4;
  string kind = 5;
  string by = 6;
}

message Opinion {
  string model = 1;
  string text = 2;
  google.protobuf.Timestamp created_at = 3;
}

message ListDecisionsResponse {
  repeated DecisionLogEntry entries = 1; // newest first
  int32 total = 2;         // before limit/offset, within window
  repeated string warnings = 3; // corrupt-line warnings
}
```

## Semantics

- Newest-first; default window is last 180 days inclusive on `decided_at` when since/until unset.
- Entries older than 180 days never returned (MAY be deleted on disk).
- Filters conjunctive; disagreeing repo+case_id → empty entries, no error.
- Read-only; follower serves it (matches Snapshot follower read).
- No auth beyond existing hub caller (owner + follower read).
- Backward compatible: older hubs return UNIMPLEMENTED; older clients ignore unknown fields.

## Verification

- `internal/api/convert_test.go` round-trip for `DecisionLogEntry`.
- `make proto && make proto-breaking` passes (additive check).
- `internal/api/server_test.go` mock Backend verifies filtering.

## Related spec requirements
FR-014, FR-013, FR-015; SC-004 (perf), SC-008 (retention).
