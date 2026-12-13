# Contract: MCP Tools — Supervisor Case Actions

Source: `cmd/gh-hud/mcp.go` (existing registration
site for the MCP tools, via
`github.com/modelcontextprotocol/go-sdk/mcp`).

## Tool: hud_cases (augmented)

Existing tool that lists cases. After this feature
it MUST include `actions` in each decision payload
without requiring a new parameter.

### Input

No change. Existing input schema unchanged.

### Output

Each case's decision shape becomes:

```json
{
  "id": "shared_failure|jflowers/gh-hud|ci",
  "kind": "shared_failure",
  "repo": "jflowers/gh-hud",
  "check": "ci",
  "facts": { "prs": [101, 102], "on_base": false },
  "decision": {
    "case": "shared_failure|jflowers/gh-hud|ci",
    "kind": "escalate",
    "summary": "ci fails on lint: …",
    "options": ["Re-run the workflow"],
    "actions": [
      {
        "kind": "rerun_workflow",
        "label": "Re-run ci",
        "repo": "jflowers/gh-hud",
        "run_id": 123456789,
        "pr_numbers": [101, 102],
        "check": "ci"
      }
    ],
    "by": "hud-supervisor",
    "decided": "2026-12-12T10:00:00Z"
  }
}
```

- `actions` is absent or `[]` for decisions without
  actions (backward-compat).
- Tool description MUST be updated to mention that
  decisions may carry executable actions with
  `kind`, `label`, and execution parameters.

## Tool: hud_case_action (new)

Executes one case action by index. Delegates to the
Hub's `ExecuteCaseAction`; the MCP process does not
speak to GitHub directly.

### Input schema

```json
{
  "type": "object",
  "required": ["case_id", "action_index"],
  "properties": {
    "case_id": {
      "type": "string",
      "description": "Case identifier, e.g. shared_failure|owner/repo|check"
    },
    "action_index": {
      "type": "integer",
      "minimum": 0,
      "description": "Zero-based index into decision.actions"
    }
  },
  "additionalProperties": false
}
```

- `action_index` MUST be an integer; non-numeric or
  negative input MUST return a tool error with a
  human-readable message.
- `case_id` MUST be non-empty and within the FR-006
  input bounds (at most 512 characters, no control
  characters or newlines); input failing those bounds
  MUST return a tool error before any lookup, and
  unknown id MUST return a tool error with
  `"no such case …"`-style detail.

### Output schema

Success (text content):

```json
{
  "result": "Re-ran workflow 123456789 on jflowers/gh-hud",
  "status": "ok"
}
```

Undo-tier pending:

```json
{
  "result": "Push will occur in ~5 s. Call hud_cancel_action to cancel, or wait.",
  "status": "pending_undo"
}
```

Error (tool error with text):

```
Error: action 5 is out of range for decision "…"
       (has 2 actions)
```

### Error handling

- Index out of bounds → tool error with index + count.
- Case unknown → tool error with case id.
- Decision superseded → tool error via Hub's
  `FAILED_PRECONDITION` detail.
- GitHub API error → success envelope with
  `status: "error"` and human-readable `result`
  (not a tool transport error), per FR-017.
- To cancel a `pending_undo` action, call the
  `hud_cancel_action` tool (see below).

### Tool description (for model)

Must state that the tool accepts `case_id` +
`action_index` and returns the execution result, and
reference that `hud_cases` lists available actions.
Include `kind`, `label`, and parameters hint in the
description so the model can choose the right index.

## Tool: hud_cancel_action (new)

Cancels one pending undo-window action. Delegates to
the Hub's `CancelPendingAction`; valid only while
the referenced action is in `pending_undo` state.
Authorization and audit are identical to
`hud_case_action` (FR-018).

### Input schema

Identical to `hud_case_action`: required `case_id`
(string) + `action_index` (integer ≥0),
`additionalProperties: false`.

### Output schema

```json
{
  "result": "Cancelled pending action 1 for case …",
  "status": "cancelled"
}
```

### Error handling

- No pending action for that `case_id` +
  `action_index` → tool error (nothing to cancel).
