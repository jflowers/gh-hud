# Contract: MCP tool — hud_decisions

**Registration**: `cmd/gh-hud/mcp.go` registers read-only tool `hud_decisions`.

## Tool Definition

```json
{
  "name": "hud_decisions",
  "description": "List durable supervisor decision log entries (read-only). Filters on repo, case_id, time window. Newest first, 180-day window.",
  "inputSchema": {
    "type": "object",
    "properties": {
      "repo": { "type": "string" },
      "case_id": { "type": "string" },
      "since": { "type": "string", "description": "RFC3339 or duration like 7d ago" },
      "until": { "type": "string" },
      "settled_by": { "type": "string", "enum": ["owner","council","rule"] },
      "outcome": { "type": "string", "enum": ["unknown","check_passed"] },
      "limit": { "type": "integer", "minimum": 1, "maximum": 1000 },
      "offset": { "type": "integer", "minimum": 0 }
    }
  }
}
```

## Tool Semantics

- Maps 1:1 to `ListDecisions` RPC semantics (see `hub-api.md`).
- Read-only: MUST NOT offer write operation (FR-012).
- Reverse chronological order; respects 180-day inclusive window.
- Empty filter returns empty `entries: []` with no error.
- Reuses existing MCP read transport/auth; no new auth.

## Response

```json
{
  "entries": [ { /* DecisionLogEntry */ } ],
  "total": 42,
  "warnings": []
}
```

Entry shape mirrors proto `DecisionLogEntry` camelCase.

## Verification

- Call with `case_id=shared_failure|acme/app|ci` returns only that case (US3 AC3).
- Unauthenticated caller that can read other snapshots can call it (no write gate).

## Related spec requirements
FR-012, FR-014, FR-009.
