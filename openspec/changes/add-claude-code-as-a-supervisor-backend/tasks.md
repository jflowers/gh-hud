# Tasks

## 1. Config: per-kind supervisor harness

- [x] 1.1 Add `[supervisor.kinds.<kind>]` with
  `agent` and `model` in
  `internal/config/config.go`, with one
  model-shape validator in `internal/config`
  shared by `[supervisor.kinds]` and
  `[agents.<name>]` models (a single token, at
  most one `/`, each segment matching
  `^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`, total
  ≤128, no empty segment — never a regex copy
  beside the supervisor table), and verify
  `TestLoad` in
  `internal/config/config_test.go` covers unset
  kind defaults and `FR-001`.
- [x] 1.2 Add load warnings for unknown kind,
  unknown agent, invalid model and an
  unparsable `[supervisor.kinds]` table in
  `internal/config/config.go`, each naming the
  kind and value with the value sanitized
  (control characters stripped, truncated)
  before it reaches any log, with the kind then
  behaving
  as unset, and verify they appear without
  failing load (`FR-001`).
- [x] 1.3 Add the single kind-to-harness
  resolver `supervisorHarness(kind)` in
  `internal/dispatch/supervisor_run.go` and
  verify every caller uses it (design D2/D11).
- [x] 1.4 Phase checkpoint: `go test -race
  ./internal/config ./internal/dispatch`
  passes.

## 2. Claude harness: argv, env, settings
isolation

- [x] 2.1 Build Claude argv with `-p`,
  `--json-schema` and `lean.Env` scrubbing
  (`ANTHROPIC_*`/`CLAUDE*` gone, login kept,
  nothing scrubbed logged, `GH_TOKEN` set
  explicitly to the hub wrapper's token and
  every other `GH*`/`GITHUB*` variable unset),
  with
  `--strict-mcp-config` and `CLAUDE_CONFIG_DIR`
  isolated at 0700/0600 within
  `StateDir/supervisor` with symlink traversal
  refused, plus the `claude` binary gate from
  FR-002: version checked against the pinned
  minimum (below → refuse, unbypassable),
  SHA256/sigstore verified where the
  distribution provides them (failure → refuse,
  unbypassable), and where neither is available
  the binary is unverified — refused unless
  `[agents.claude.allow_unverified]` is
  explicitly set, in which case the run proceeds
  with the version logged for audit, in
  `internal/lean/claude.go`
  (reusing `Env` from `internal/lean/lean.go`),
  and verify a unit test asserts the flags, the
  scrubbed env, the permissions, the version
  pin, the unverified-binary gate and the PATH
  resolution (`FR-002`).
- [x] 2.2 Create
  `internal/dispatch/supervisor.schema.json`
  encoding the shared answer type
  (`Decision`/`Action`, defined in
  `internal/dispatch/supervisor.go`: required
  `action` enum `link_fix`/`escalate` plus
  per-kind variants, required/optional fields
  per the schema, unknown or missing required
  fields rejected), embed it (`go:embed`) so the
  Claude harness passes its path to
  `--json-schema`, share the type between
  harnesses, verify both parsers validate every
  answer against it,
  and verify a schema-invalid or non-JSON
  answer fails closed — the run counts as
  failed, the case waits with a reason naming
  the malformed answer, and no retry is
  scheduled from it (design D11, the
  schema-sharing risk, `FR-002`).
- [x] 2.3 Phase checkpoint: `go test -race
  ./internal/lean ./internal/dispatch`
  passes.

## 3. Tool allowlist: read-only gh

- [x] 3.1 Enforce the read-only `gh` allowlist
  from `hud-supervisor.md` (`gh pr
  view/list/checks/diff`, `gh run view/list`,
  `gh issue view`, all with `-R`) in both
  harnesses, validating every claimed command
  through `internal/dispatch/supervisor_execute.go`
  — argument vectors, never a shell — refusing
  any claimed command with shell
  metacharacters (`;`, `&`, `|`, backticks,
  `$( )`, redirects), a `-R` value that isn't
  a valid `owner/repo` — validating with the
  canonical repo shapes from
  `internal/releases/validate.go` (shared or
  extracted, never re-derived), extended with
  the argv bounds: owner not starting or
  ending with a hyphen, name starting with a
  letter or digit, so `owner/-evil` and
  `owner/.hidden` are refused — or anything
  outside the set; flags are bounded the same
  way (beyond `-R` and the positional id or
  number, only `--log-failed` on `gh run view`
  and `--branch main` on `gh run list`; every
  other flag — explicitly `--hostname`,
  `--jq`, `--template`, `--field` — refused),
  and verify the tests that a
  write
  (`gh pr merge`), `gh auth`, a `gh api` write
  verb, a metacharacter payload, a
  malformed `-R` value and a `--hostname`
  payload are refused pass
  (`FR-003`).
- [x] 3.2 Phase checkpoint: `go test -race
  ./internal/dispatch` passes.

## 4. Retry: same-session resume

- [x] 4.1 Resume a retry in the same Claude
  session — `--session-id` from the first run,
  validated (non-empty, at most 128 chars,
  `^[A-Za-z0-9_-]+$`); an invalid or absent id
  makes the retry carry the full brief — in
  `internal/lean/claude.go`, and verify the
  retry carries the session id and the fallback
  carries the brief (`FR-004`).
- [x] 4.2 Phase checkpoint: `go test -race
  ./internal/lean ./internal/dispatch`
  passes.

## 5. Failure: no fallback, wait with reason

- [x] 5.1 On Claude logged-out / missing /
  rate-limited / isolation-setup failure
  (permission denied, disk full, read-only
  filesystem), do not switch to opencode in
  `internal/dispatch/supervisor_run.go`; the
  case waits with the reason and verify the
  opencode path is not called for every case,
  including the config-dir failure (`FR-005`).
- [x] 5.2 Add the runner-unavailable alert from
  #1011 (if missing) with
  `ALERT_TYPE_RUNNER_UNAVAILABLE`, allocating
  the next free value from
  `proto/ghhud/v1/hub.proto` at implementation
  time (never a literal), deduped per (item,
  kind, canonical reason code — one of
  FR-006's eight: `logged-out`, `rate-limited`,
  `missing-binary`, `isolation-failure`,
  `timeout`, `oom`, `schema-invalid`,
  `generic-exec`; raw detail hashed for the
  key, body truncated to 200 chars), at most
  one alert per (item, kind, code) per hour,
  and verify the alert test
  and `make proto-breaking` pass (`FR-006`).
- [x] 5.3 Parse and validate rate-limit
  `reset_at` — an RFC 3339 timestamp with a
  timezone offset, anything else malformed
  (missing/malformed/past → wait
  with reason, no retry loop) and schedule one
  retry clamped to 60s–1h with bounded jitter
  (uniformly 0–10% of the clamped delay; a
  second rate limit waits again with no
  further retry) in
  `internal/dispatch/supervisor_run.go`;
  verify the timed-retry and bad-`reset_at`
  tests pass (`FR-007`).
- [x] 5.4 Phase checkpoint: `go test -race
  ./internal/dispatch ./internal/api`
  passes.

## 6. System prompt: untrusted-text rule

- [x] 6.1 Carry the #1008 untrusted-text rule
  (`lean.Boundary`, `internal/lean/lean.go`)
  in the Claude supervisor system prompt
  (`internal/lean/claude.go`) and verify it
  appears in the built prompt (`FR-008`).
- [x] 6.2 Phase checkpoint: `go test -race
  ./internal/lean` passes.

## 7. Allowlist: Anthropic repo gate

- [x] 7.1 Reuse `[agents.claude]`'s
  `Covers(repo)` gate
  (`internal/config/agents.go`) for Claude
  supervisor runs in
  `internal/dispatch/supervisor_run.go`, first
  validating the repo against the canonical
  repo shapes from FR-003
  (`internal/releases/validate.go`, shared or
  extracted — a malformed repo fails closed to
  opencode with a visible reason naming the
  malformed value), failing
  closed when the section is
  absent/empty/unreadable/unparsable (every
  repo uncovered → opencode with a visible
  reason), and verify disallowed and uncovered
  repos never send code to Anthropic while
  covered repos may use Claude (`FR-009`).
- [x] 7.2 Phase checkpoint: `go test -race
  ./internal/dispatch` passes.

## 8. Tokens per run

- [x] 8.1 Record `Usage` — a dispatch-owned
  type in `internal/dispatch/usage.go` shaped
  like proto `RunUsage`, filled by each
  backend at its seam (`*lean.Usage` converted
  for lean runs, JSON lines parsed for
  opencode) — and `Harness` (`lean` or
  `opencode`, `Run.harness`'s vocabulary; the
  config's `agent = "claude"` records as
  `lean`) for Claude runs, as additive proto
  fields (`proto/ghhud/v1/hub.proto`, an
  `internal/api/convert.go` line, non-zero
  round-trip, `make proto`), and verify
  `Proposals()` carries them and opencode
  tokens are still recorded (`FR-010`).
- [x] 8.2 Phase checkpoint: `go test -race
  ./internal/dispatch ./internal/api` passes
  and `make proto` is clean.

## 9. Docs: lean-epic-runner successor and README

- [x] 9.1 Update
  `openspec/changes/lean-epic-runner/proposal.md`'s
  out-of-scope note, the "runs stay on
  opencode" text in
  `openspec/changes/lean-epic-runner/design.md`
  (D6) and the code comment that repeats it,
  and the README's supervisor section, so all
  name this change, and document
  `[supervisor.kinds.<kind>]` in the README
  (seven kinds, agent/model, unset default, load
  warnings) plus operator-visible behaviors from
  FR-011: `[agents.claude]` allowlist gate and its
  visible wait reason, wait-with-reason vs fallback
  to opencode, runner-unavailable alert display,
  rate-limit clamped retry timing (60s–1h with
  jitter), and per-run `Usage`/`Harness`
  (`lean`/`opencode`) fields (`FR-011`, design D10).
- [x] 9.2 Add a CHANGELOG entry under
  `[Unreleased]` and update `AGENTS.md` where it
  describes the supervisor's harness, in the
  same PR (`FR-011`).
- [x] 9.3 Phase checkpoint: `make ci` passes.

## 10. Integration

- [x] 10.1 Run `make ci`, `make proto`,
  `make proto-breaking`, `make mac-check` and
  `make android` (proto/ changes regenerate
  the Swift and Kotlin clients) and verify
  they pass.
