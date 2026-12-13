# Contract: Supervisor Prompt — Structured Actions

Source: `internal/dispatch/opencode/agents/hud-supervisor.md`
(parsed via `internal/dispatch/supervisor_run.go`:
`lastJSONBlock` / `agentJSON`).

## Existing allowed answers (unchanged)

1. `link_fix`:
   ```json
   {
     "case": "<case id>",
     "kind": "link_fix",
     "fix_pr": 123,
     "summary": "<evidence>"
   }
   ```
2. `escalate` (prose-only):
   ```json
   {
     "case": "<case id>",
     "kind": "escalate",
     "summary": "<what and why, <300 chars>",
     "options": ["<option>", "<option>"]
   }
   ```

## New allowed answer: escalate with actions

Optionally each option MAY carry a structured action.
The answer shape becomes:

```json
{
  "case": "<case id>",
  "kind": "escalate",
  "summary": "<what and why, <300 chars>",
  "options": ["Re-run the flaky workflow", "Post /ok-to-test"],
  "actions": [
    {
      "kind": "rerun_workflow",
      "label": "Re-run ci",
      "repo": "jflowers/gh-hud",
      "run_id": 123456789,
      "pr_numbers": [101, 102],
      "check": "ci"
    },
    {
      "kind": "post_comment",
      "label": "Post /ok-to-test",
      "repo": "jflowers/gh-hud",
      "pr_numbers": [101],
      "comment": "/ok-to-test",
      "check": "ci"
    }
  ]
}
```

- `actions` is optional. When absent, the behavior is
  identical to the prose-only `escalate`.
- When present, `actions.length` SHOULD correspond
  loosely to `options.length` but the server does not
  require 1:1. Every action SHOULD be paired with a
  readable option so older clients still convey it.
- `kind` MUST be one of:
  `rerun_workflow`, `rerun_check`, `reinspect`,
  `post_comment`, `noop_push`, `dispatch`.
  Any other value fails validation.
- `label` is required, non-empty, ≤60 chars.
- Per-kind params (see `data-model.md`) are required
  when that kind is used.

## Validation & retry

- The Go side parses the last fenced
  ` ```json` block via `agentJSON`. The JSON block is
  first unmarshalled into a `Decision`-like struct
  augmented with `Actions []CaseAction`.
- If `Validate()` fails (unknown kind, missing required
  param, `label` length, `comment` empty, `run_id <=0`,
  comment command off the safe-command allowlist),
  the error is rendered as a `## Your previous answer
  was refused` message and `askAgent` retries once
  with the agent's session preserved.
- After a second failure the run becomes a prose-only
  escalation (`"the supervisor found no answer: …"`),
  identical to today's no-answer path.
- Structural operations (`merge`, `close`, branch
  protection, gate rules) MUST NOT be emitted as
  actions; if the prompt text suggests them they
  belong in `options` only. The allowlist in
  `supervisor_action.go` enforces this.

## Brief additions

`supervisorBrief` SHOULD append a short actions
section to the prompt:

> If you can determine the concrete GitHub resource
> (workflow run ID, check job name, comment text,
> branch) for a suggestion, include an `actions`
> array with typed entries alongside `options`.
> Only emit actions for the kinds listed above;
> anything structural stays prose-only. Only emit
> actions scoped to the case's own repositories —
> validation rejects out-of-scope repos. Comment
> actions MUST carry only commands from the repo's
> safe-command allowlist (`/ok-to-test`, `/retest`,
> `/fs-review`, `/fs-fix`); validation refuses any
> other comment command — put unlisted suggestions
> in `options` as prose instead.

The brief SHOULD NOT inflate with large PR payloads;
the case facts (`prs`, `on_base`, `base_oid`) plus
the existing case context remain the grounding data.
