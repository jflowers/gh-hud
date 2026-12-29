# Proposal

## Why

Today `askAgent` always runs opencode, so every
supervisor decision goes through one harness. The
owner wants to choose the harness per kind of run
— case, release, epic, piece, finding, replies,
summary — picking Claude Code where it helps and
keeping opencode elsewhere, without touching the
other pieces of epic #1029.

## What Changes

- `[supervisor]` gains per-kind agent and model
  selection. A kind left unset behaves as today
  (opencode).
- A Claude supervisor run uses `-p` with
  `--json-schema`, reuses `internal/lean`'s env
  scrubbing, and loads no user settings, plugins
  or MCP servers.
- The Claude run can use only the read-only `gh`
  commands the opencode supervisor may. A write
  command is refused.
- A retry resumes the same Claude session.
- When Claude is logged out, rate-limited,
  missing or fails any other way — a timeout, a
  schema-invalid or non-JSON answer, a generic
  exec error — the run does not fall back to
  opencode. The case waits for the owner with the
  reason, and gh-hud raises the runner-unavailable
  alert from #1011 (added here if missing). A rate
  limit is retried after it resets.
- The run's system prompt carries the
  untrusted-text rule from #1008.
- `lean-epic-runner` left the supervisor's own
  runs on opencode as out of scope. This change
  takes that up and updates its proposal text and
  the README.
- Repos whose code must not go to Anthropic use
  opencode, by the same allowlist as
  `[agents.claude]`.
- Tokens per run are recorded for both backends.

## Capabilities

### New Capabilities

- `supervisor-claude-backend`: the supervisor's
  harness choice per kind, the Claude run's
  isolation and tool allowlist, retry and session
  resume, failure handling without fallback,
  the runner-unavailable alert and rate-limit
  backoff, the untrusted-text system prompt rule,
  the Anthropic allowlist, and per-run token
  accounting.

### Modified Capabilities

- `lean-epic-runner` — this change's MODIFIED
  delta supersedes its FR-009 bound "the review
  itself MUST run on opencode": the review now
  runs on the harness `[supervisor.kinds.<kind>]`
  picks. Its proposal text and the README are
  updated as documentation.

## Impact

- `internal/dispatch/supervisor_run.go` — the
  per-kind harness dispatch, retry, failure and
  token paths.
- `internal/lean/` — the Claude run shape
  (`-p`, `--json-schema`, env scrubbing, no
  settings/plugins/MCP) and `gh` allowlist reuse.
- `internal/config/` — `[supervisor]` per-kind
  agent/model and the Anthropic allowlist.
- `internal/hub/` — the runner-unavailable alert
  from #1011 (added if absent) and its display.
- Docs — README, CHANGELOG and
  `lean-epic-runner`'s out-of-scope note.
- `proto/ghhud/v1/hub.proto` — the
  runner-unavailable alert type (additive) and
  the new `Usage`/`Harness` fields where they
  travel to clients.

## Constitution

- **I. The Owner Decides** — unchanged: a
  Claude supervisor proposal still needs the
  owner's act unless `[supervisor]` is `act`.
- **II. Never Lose Work** — no impact: the
  supervisor proposes, it never discards work.
- **III. Fail Closed, and Say Why** — a Claude
  run that can't start waits with its reason
  and raises the runner-unavailable alert; an
  absent or unreadable `[agents.claude]`
  allowlist means no Claude, with the reason
  visible.
- **IV. One Hub, Many Clients** — the alert
  type and any `Usage`/`Harness` fields are
  additive proto changes; existing fields keep
  their meaning and older clients keep working.
- **V. Least Access** — the Claude run reuses
  `internal/lean`'s env scrubbing, is held to
  the read-only `gh` allowlist, validates every
  config and agent-reported value (agent,
  model, session id, `reset_at`) before it
  reaches a command, path or API URL, and never
  logs tokens.
- **VI. Tests Prove Behavior** — every
  requirement has a test that fails without it,
  including the refusal paths (write command
  refused, invalid config ignored with a
  warning, bad `reset_at` waits).

## Content

This capability is announcement-worthy: a
second supervisor backend chosen per kind
changes how the hub is configured and
observed. Flag it for release notes and a blog
post when it ships — the post MUST cover the
per-kind `[supervisor.kinds.<kind>]`
configuration, the `[agents.claude]` allowlist
gate, runner-unavailable alert and wait reasons,
rate-limit retry timing, and token/harness
observability. The operator-facing workflow —
picking agent/model per kind, the `[agents.claude]`
gate, wait reasons, the runner-unavailable alert,
rate-limit retry timing — needs README config-
reference coverage (required by FR-011); a
tutorial MAY follow later and, if deferred, the
CHANGELOG entry MUST note it as a follow-up.
