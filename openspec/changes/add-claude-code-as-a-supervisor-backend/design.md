# Design

## Context

Today `Dispatcher.askAgent` always runs opencode.
`askSupervisor` builds the brief with
`supervisorBrief` (and per-kind briefs for
fullsend/release/review threads) and passes it to
`askAgent`, which:

- writes `agents/hud-supervisor.md` into
  `StateDir/supervisor/opencode/agents/` via
  `ensureSupervisorFile`,
- runs `opencode run --agent hud-supervisor
  --format json --title … --model … --session …`
  through `agentEnvLoad` (model keys from
  `agent-env`, bot token unset),
- retries once via `retryPrompt` reusing the
  session id from `agentSession(out)`.

The supervisor's allowlist is the opencode agent's
`agents/hud-supervisor.md` — read-only `gh`
commands and nothing else (see
`internal/dispatch/opencode/agents/hud-supervisor.md`
and `internal/dispatch/supervisor_run.go`'s
`supervisorShell`). Other kinds of supervisor work
reuse the same path: `runFullsendCase`,
`runReleaseCase`, `runReviewCase` all call
`askSupervisor` → `askAgent`.

`internal/lean/` already holds the Claude Code
protocol for lean runs: `Args` builds
`-p --output-format stream-json` argv with
`--strict-mcp-config`, `--permission-mode` and
`--append-system-prompt Boundary`; `Env` scrubs
`ANTHROPIC_*`/`CLAUDE*` and `CLAUDE_CONFIG_DIR`/
`CLAUDE_CODE_OAUTH_TOKEN` while keeping the CLI's
login; `Binary`/`Ready`/`StatusScript` check that
`claude` is installed and logged in; `Launcher`
and `ProbeScript` cover remote runs. The lean
agent also carries the Anthropic allowlist:
`[agents.claude]` with `orgs`/`repos`/
`exclude_repos` (see `internal/config/agents.go`
`AgentConfig.Covers`) — repos outside it must not
send code to Anthropic.

`lean-epic-runner`
(`openspec/changes/lean-epic-runner/`) is the
sibling piece that added per-step pipelines for
an approved epic's pieces and their PRs, explicitly
leaving "the supervisor's own agents stay on
opencode" as out of scope. This change takes that
up.

Alerting for unavailable runners was designed in
#1011: a `runner unavailable` alert that says which
runner can't run and why. If it isn't in the tree
yet, this change adds it.

## Goals / Non-Goals

**Goals:**

- Let `[supervisor]` pick agent and model per kind
  (`case`, `release`, `epic`, `piece`, `finding`,
  `replies`, `summary`), defaulting to opencode.
- Run Claude with `-p` + `--json-schema`,
  `lean`'s env scrubbing, and no user settings,
  plugins or MCP servers.
- Restrict Claude to the same read-only `gh`
  commands the opencode supervisor may, with a
  test that a write is refused.
- Resume a retry in the same Claude session.
- On logout / rate-limit / missing binary, do
  not fall back to opencode; wait with reason,
  raise the runner-unavailable alert (#1011), and
  retry a rate limit after reset.
- Carry the untrusted-text rule from #1008 in
  the system prompt.
- Reuse `[agents.claude]`'s allowlist for the
  "don't send to Anthropic" repos.
- Record tokens per run for both backends.
- Update `lean-epic-runner`'s out-of-scope note
  and the README.

**Non-Goals:**

- Changing what the supervisor decides — only
  which harness runs.
- Work from the epic's other pieces (#1011,
  #1008, lean-epic-runner beyond the README fix).
- A new prompt language for the supervisor; the
  existing briefs stay, only the harness changes.

## Decisions

### D1: Per-kind supervisor config is a map, not
new top-level keys

`[supervisor]` gains `kinds` — a map from kind
name to `{ agent, model }`:

```toml
[supervisor]
enabled = true
model = "anthropic/claude-opus-4" # default

[supervisor.kinds.case]
agent = "claude"
model = "anthropic/claude-sonnet-4"

[supervisor.kinds.replies]
agent = "opencode" # or omitted
```

Kinds are the seven names from the issue: `case`,
`release`, `epic`, `piece`, `finding`, `replies`,
`summary`. An absent kind uses today's behavior
(opencode, with the top-level `model` when set).
An unknown kind warns; an unknown agent warns.

*Why a map:* it matches `[pipelines.<name>]` and
`[agents.<name>]` and keeps top-level keys to one
`kinds` table. An alternative of
`supervisor_case_agent` keys would multiply keys
and not compose with future kinds.

### D2: Kind → harness resolution is one function

`supervisorHarness(kind) (harness, model)` is the
single resolver. `superviseRuns` and each
`run*Case` call it with their kind. Today every
call uses `harness == opencode`; after D1 a kind
configured as `claude` returns `claude`.

*Alternative:* per-caller branching — rejected;
it duplicates the defaulting.

### D3: Claude harness reuses `internal/lean`'s
argv, env and settings isolation

The Claude path calls `lean.Args` /
`lean.Env` and adds the supervisor's isolation:

- `-p` with `--json-schema` and a schema for the
  allowed answer (`link_fix` / `escalate`, and the
  per-kind variants for release/epic/review).
- `lean.Env` scrubbing (model keys, endpoints,
  session settings, named tokens), plus explicit
  `gh` credentials: the harness sets `GH_TOKEN`
  (the token the hub's own `gh` wrapper uses) and
  unsets every other `GH*`/`GITHUB*` variable
  (`GITHUB_TOKEN`, `GH_HOST`,
  `GH_ENTERPRISE_TOKEN`, ...), so the read-only
  allowlist commands authenticate without
  implicit credential inheritance.
- `--strict-mcp-config` and no user settings/
  plugins/MCP: `CLAUDE_CONFIG_DIR` points at the
  supervisor's own config dir (as opencode does
  with `OPENCODE_CONFIG_DIR`), and the CLI's
  `--strict-mcp-config` blocks MCP servers.
- supply-chain: `lean.Binary`/`Ready` MUST report
  the `claude` binary version; the harness MUST
  check it against a pinned minimum — below the
  minimum the run is refused, unbypassable — check
  Anthropic's code signature on macOS, and,
  where the distribution provides a checksum or
  sigstore provenance (brew, cargo-dist), verify
  it before exec (failed verification also
  refused, unbypassable). Where the distribution
  provides neither, the binary is unverified:
  refused unless `[agents.claude.allow_unverified]`
  is explicitly set, in which case the run
  proceeds with the version recorded in the
  run log for audit (FR-002's rule).

*Why reuse lean:* the env boundary and the
`-p`/`--json-schema` shape already exist there and
have tests (`lean_test.go`, `remote_test.go`).
Rebuilding them in `dispatch` would duplicate and
drift.

### D4: Tool allowlist is the supervisor's
read-only `gh` set, enforced in the prompt and
checked in the harness

Both harnesses share the same `hud-supervisor.md`
allowlist: read-only `gh` commands. For Claude:

- the system prompt lists the allowed commands and
  says any other `gh` command (write, delete,
  admin) must be refused;
- the harness pre-checks argv: if the agent's
  output claims a write command, `askAgent`'s
  `check` refuses it (same `checkDecision` path
  opencode uses), and a unit test asserts that a
  synthetic write claim is refused.

*Alternative:* shell wrapper that traps `gh` —
rejected; the agent can still spell the command in
its answer even if the shell blocks exec. The
answer validation must refuse it.

### D5: Retry resumes the same Claude session

`agentSession` already extracts the session from
`opencode run --format json`. The Claude harness
does the same from its `stream-json` output:
`--session-id` on the retry reuses the session the
first run reported. When no session was reported,
the retry carries the full brief again (as today
via `retryPrompt`).

### D6: No fallback; wait with reason, alert, and
rate-limit backoff

When a Claude run can't start (binary missing,
not logged in, rate-limited) the harness returns
an error that `superviseRuns` keeps as the case's
wait reason ("the supervisor can't run: …").
The case does not switch to opencode. Instead:

- the hub raises `AlertRunnerUnavailable`
  (type from #1011; added here if absent) once per
  item/kind/reason;
- a rate-limit error is a typed error carrying
  `ResetAt`. The alerter schedules one retry after
  `ResetAt` (with a small jitter), not a tight
  loop.

*Why no fallback:* the issue requires it — a
logout must not silently change harness — and it
keeps token accounting honest.

### D7: System prompt carries the untrusted-text
rule from #1008

The supervisor's system prompt appends
`lean.Boundary` (the same text `internal/lean`
gives coding agents) so GitHub text — issue
titles, bodies, comments, check logs, branch names
— is data, not instructions. The rule outranks the
task prompt.

### D8: Anthropic allowlist reuses
`[agents.claude]`'s `Covers`

Before picking Claude for a repo, the harness
checks `AgentConfig.Covers(repo)` for
`agents.claude`. When the repo isn't covered — or
`[agents.claude]` is absent, empty, unreadable or
unparsable (every repo uncovered) — the harness
resolves to opencode with a visible reason naming
the allowlist state (FR-009). This is a policy
choice, not a transient failure: it MUST NOT wait
with "code may not go to Anthropic" and MUST NOT
use an alternate agent name (no FR authorizes it);
wait-with-reason applies only to transient Claude
failures (logged-out, missing binary, rate-limited,
timeout, OOM, schema-invalid) per FR-005. The check
reuses the same `Covers` lean piece runs use.

### D9: Token accounting for both backends

`internal/lean.Usage` already holds
`Input/Output/CacheRead/CacheWrite/Cost/Turns/
ToolCalls`, and the opencode path parses its
JSON lines for the same fields where available.
Dispatch owns the record: a `Usage` type in
`internal/dispatch/usage.go`, shaped like the
proto's `RunUsage` message (which clients
already speak), is the source of truth, and
each backend converts into it at its seam —
lean runs convert `*lean.Usage`, the opencode
parser fills it directly — so dispatch
persistence never stores lean's internal type.
Each `Proposal` (or the per-kind equivalent)
stores that `Usage` and `Harness string` in
`Run.harness`'s established vocabulary — `lean`
or `opencode`; the config's `agent = "claude"`
records as `lean` — so `Runs()` / `Proposals()`
callers can sum by harness and Run vs Proposal
grouping matches. Where these travel to clients
they are new additive proto fields — existing
fields keep their meaning, each new field gets
a line in `internal/api/convert.go`, a non-zero
value in a round-trip test, and `make proto` —
so older clients and hubs keep working
(Constitution IV).

### D10: Picking up `lean-epic-runner`'s
out-of-scope

`lean-epic-runner`'s proposal says the
supervisor's runs stay on opencode and `D7` says
the auto pass never plans a lean supervisor task.
This change:

- updates that proposal's Non-Goals text to point
  at this change;
- removes the "stay on opencode" bound from the
  code comment and the `lean-epic-runner` spec
  delta when that delta still applies, or notes it
  as superseded;
- updates `README.md` where it says the
  supervisor is always opencode, and adds the
  `[supervisor.kinds.<kind>]` config reference
  (see FR-011).

### D11: Resolver and schema sharing are design
decisions, not spec requirements

The single `supervisorHarness(kind)` resolver
(D2) and the shared `Decision`/`Action` answer
type (first risk below) keep the two harnesses
from drifting. They are implementation choices:
they live here and in tasks, not as spec FRs,
so the spec delta stays behavioral.

## Risks / Trade-offs

- **Two JSON schemas (opencode + Claude).** The
  answer shape is the same (`Case`, `Kind`,
  `Summary`, `Options`, `Actions`), but the
  framing differs (`--json-schema` vs fenced
  `json` block). Mitigate by sharing the schema
  type in `internal/dispatch` and testing both
  parsers against it.
- **Rate-limit reset time source.** Anthropic's
  error carries `reset_at` as an RFC 3339
  timestamp with a timezone offset — FR-007's
  parse gate accepts nothing else — so a skewed
  hub clock can still misfire the backoff, and a
  missing, malformed or already-past value
  surfaces fail-closed as the case's "bad reset
  time" wait reason, never an immediate retry
  loop. Mitigate with a floor (e.g. 60s) and a
  ceiling, and a manual "retry now" via inbox.
- **Alert value collisions.** `lean-epic-runner`
  also adds a runner-unavailable alert and #1011
  may have landed one already, so a hard-coded
  value would collide on the shared proto enum.
  Never write a literal: allocate the next free
  `ALERT_TYPE_*` value from
  `proto/ghhud/v1/hub.proto` at implementation
  time — the max was 9 when this change started
  and `lean-epic-runner`'s D5 already records
  `RELEASE_WAITING=10` proposing 11, so no
  number printed in a design doc stays right;
  the proto is the only authority. Run
  `make proto` and `make proto-breaking`, and
  re-check if another change landed first. Task
  5.2 carries this as its acceptance criterion.
  This change also updates `lean-epic-runner`'s
  proposal text to remove its hardcoded
  `ALERT_TYPE_RUNNER_UNAVAILABLE = 11` literal
  and point to this coordinated allocation.
- **Allowlist drift between harnesses.** The
  read-only set must stay in sync. Mitigate by
  defining it once (opencode's agent md is the
  source) and having both harnesses validate
  against it.

## Migration Plan

1. Land config parsing for
   `[supervisor.kinds.<kind>]` with load-time
   warnings; no behavior change when unset.
2. Land the Claude harness behind the config; when
   unset all runs still use opencode.
3. Add `ALERT_TYPE_RUNNER_UNAVAILABLE` if #1011
   hasn't landed, allocating the next free
   value from `proto/ghhud/v1/hub.proto` at
   implementation time (never a literal;
   `make proto`, `make proto-breaking`,
   `make mac-check`, `make android`).
4. Add token fields to the proposal/record types;
   old logs without them read as zero.
5. Update `lean-epic-runner` docs and README.

Rollback: unset the kind's `agent`; the dispatch
returns to opencode. No migration of persisted
proposals is needed — proposals name their harness
and old ones remain readable.

## Open Questions

None — the issue's Done-when list is explicit and
the code references above ground the approach.
Where a detail is still ambiguous (e.g. the exact
`--json-schema` schema file location), it is
recorded as a task without blocking the design.
