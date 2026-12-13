# Quickstart: Supervisor Case Actions

**Branch**: `001-supervisor-case-actions`

Validates the feature end-to-end. Run scenarios in
order; each maps to a spec scenario or FR.

## Prerequisites

```sh
git checkout 001-supervisor-case-actions
go version      # 1.27.5
make proto-check  # buf lint + codegen freshness
make test       # go test -race -shuffle=on ./...
```

Android / macOS (optional, when those surfaces are
changed):

```sh
make android    # lint + :core:test + assembleDebug
make mac-check  # swift GHHudChecks
```

## Data model & contracts

Read [data-model.md](data-model.md) for `CaseAction`
fields and execution tiers. Read
[contracts/hub-api.md](contracts/hub-api.md),
[contracts/mcp-tools.md](contracts/mcp-tools.md), and
[contracts/supervisor-prompt.md](contracts/supervisor-prompt.md)
for the wire formats.

## Scenario 1 — Actions render without error

*Spec: US 1 #4, US 3 #3, SC-004; FR-003*

Create a `shared_failure` case whose `escalate`
decision has no `actions` (empty or absent). Verify:

- Android `CaseRow` shows summary + options, no
  empty chip strip.
- TUI `caseLines` shows the case without keybind
  numbers.
- MCP `hud_cases` returns the case with `actions`
  absent or `[]`.
- `make test ./internal/dispatch -run TestDecisionsWithoutActions`
  passes.

## Scenario 2 — Supervisor emits structured actions

*Spec: US 3 #1, #2; FR-005*

Trigger a supervisor run on a known failing case
(`StateDir` has a `cases.json` entry with a failing
check, `Supervisor.Enabled = true` in `config.toml`):

```go
d.trainSnapshot() // has openCases with the failing check
d.superviseRuns() // starts runCase
```

Verify:

- The agent's JSON block contains `actions` with
  `kind`, `label`, and concrete params
  (e.g. `rerun_workflow` with `run_id`).
- Each action has a matching `options` string.
- Malformed action (missing `run_id`) triggers one
  retry with `"Your previous answer was refused"`,
  then either a corrected emission or a no-answer
  escalation.

## Scenario 3 — Execute low-risk action on tap

*Spec: US 1 #1, #2; FR-006, FR-007, SC-001, SC-003*

With a case carrying a `rerun_workflow` action
(`run_id: 123`) and a `post_comment` action
(`comment: "/ok-to-test"`), using a fake GitHub
client (`gh.Client` interface) injected on
`Dispatcher`:

```go
req := &ghhudv1.ExecuteCaseActionRequest{
  CaseId:      "shared_failure|jflowers/gh-hud|ci",
  ActionIndex: 0,
}
resp, err := client.ExecuteCaseAction(ctx, req)
// resp.Result contains human-readable success,
// resp.Status == "ok"
```

Verify:

- Hub routes to `POST /actions/runs/{run_id}/rerun`
  and returns success.
- Second action posts the comment to the target repo.
- Both surfaces surface the result (Android
  snackbar, TUI status line).

## Scenario 4 — Undo window for noop_push / dispatch

*Spec: US 2 #1-#3; FR-010, SC-006*

Tap a `noop_push` action:

```go
resp, _ := client.ExecuteCaseAction(ctx, req)
// resp.Status == "pending_undo"
```

Verify:

- Response is `pending_undo` for ~5 s; no commit
  has been pushed yet.
- Calling cancel:

  ```go
  client.CancelPendingAction(ctx,
    &ghhudv1.CancelPendingActionRequest{
      CaseId: req.CaseId, ActionIndex: 0})
  ```

  (the dedicated `CancelPendingAction` RPC; via MCP,
  the `hud_cancel_action` tool)
  returns `cancelled` and no commit ever lands.
- Letting the window expire re-validates the decision
  is still live (`CaseFacts.equal`; branch still the
  live PR head for `noop_push`) and commits the empty
  commit / dispatch and `Subscribe` delivers the final
  snapshot with `status: "ok"`; a superseded decision
  records `status: "superseded"` with no side effect.

## Scenario 5 — Android chips & TUI keybinds

*Spec: US 4 #1, #2; FR-011, FR-012, SC-002*

With actions present, open the case in each surface:

- Android: `CaseRow` shows an `AssistChip` per
  action below the summary; tapping calls
  `ExecuteCaseAction` and undo-tier chips show a
  snackbar with Undo.
- TUI: case line shows `[1] Re-run ci  [2] Post
  /ok-to-test`; pressing `1` executes index 0.
  No numbers appear when `actions` is empty.
- Verify via:
  `make android` `:core:test` (chip Compose test)
  and TUI snapshot tests for `caseLines`.

## Scenario 6 — MCP tools

*Spec: US 4 #3, #4; FR-013, SC-007*

```sh
# via the MCP inspector or mcp.go test harness
mcp_call hud_cases '{}'
# → cases[].decision.actions present

mcp_call hud_case_action \
  '{"case_id":"shared_failure|jflowers/gh-hud|ci","action_index":0}'
# → {result:"…", status:"ok"}
```

Verify out-of-bounds `action_index` returns a tool
error, unknown `case_id` returns a tool error, and
non-numeric index is rejected.

## Scenario 7 — Structural suggestions stay prose-only

*Spec: US 5 #1, #2; FR-008, SC-005*

Produce an escalation where the supervisor suggests a
branch-protection change. Verify the decision's
`options` contains the suggestion and `actions` is
empty or does not contain that suggestion. No chip
or keybind appears for it.

## Scenario 8 — Error handling & edge cases

*FR-015, FR-017, FR-019; Edge Cases*

Using the same `ExecuteCaseAction` path, verify each
returns a human-readable `result` / error without
crashing:

- Action index out of bounds.
- Unknown `case_id`.
- Superseded decision (`CaseFacts` changed between
  view and tap) → `FAILED_PRECONDITION`.
- GitHub 404 / 403 / 429 → human-readable error.
- Concurrent tap of the same index from two
  surfaces → strict first-tap-wins (FR-019): the
  first tap proceeds; the second is rejected
  immediately with `FAILED_PRECONDITION` "already
  in flight" (audit-logged, no result shared —
  never a blocking wait and never the first's
  result).

## Cleanup

```sh
rm -rf /tmp/gh-hud-test-statedir-*
make tidy && git diff --exit-code
```
