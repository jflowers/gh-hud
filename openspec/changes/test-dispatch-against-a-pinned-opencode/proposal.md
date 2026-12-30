# Proposal

## Why

`gh-hud` now parses both OpenCode v1 and v2, but CI
still exercises dispatch only against the runner's
default binary. A regression in either major's
session list, export, or permission confinement
could ship without a signal. With the fleet moving
to mixed v1/v2 in wave 1b (epic #1105), CI MUST
prove that dispatch works against pinned v1 and v2
binaries from the same commit.

## What Changes

- CI runs the dispatch suite — session, export, and
  permission tests — against pinned v1 and v2
  binaries. Each leg uses its own `XDG_CONFIG_HOME`,
  `XDG_DATA_HOME`, `XDG_CACHE_HOME`, and
  `XDG_STATE_HOME` so opencode state never leaks
  between versions.
- Tests that start an opencode server (TUI, herdr,
  permission probe) set their own port explicitly.
  Both opencode versions default to `4096`, so shared
  state would otherwise clash when the two legs run
  in parallel or on the same runner.
- The v2 leg reports its result without blocking the
  PR until #1102 and #1103 have merged; afterwards it
  becomes required. A bump of the pinned v2 version
  is a normal PR and is checked by this job.
- Pin definitions live in version-controlled files
  (for example `internal/dispatch/testdata/pin.json`
  and a new v1 pin) so a bump is reviewable, cacheable,
  and verifiable by SHA.
- `internal/dispatch` gains explicit injection
  points (Options fields or parameters) for
  per-test port and binary, plus testutil
  helpers for XDG isolation, without changing
  production defaults.

## Capabilities

### New Capabilities

- `dispatch-opencode-ci`: CI harness that verifies
  dispatch against pinned OpenCode v1 and v2
  binaries with isolated XDG directories, per-test
  ports, non-blocking-then-required v2 reporting, and
  pin-bump coverage.

### Modified Capabilities

- None — existing dispatch parsing (`dispatch-opencode-compat`)
  is unchanged; this change only exercises it in CI and
  adds test port isolation.

## Impact

- `.github/workflows/ci.yml` — new matrix job
  for v1/v2 dispatch testing; `ci-ok` aggregation
  updated to require v2 only after its dependencies
  merge; pin-bump paths trigger the job.
- `internal/dispatch/` — explicit injection
  points for port and binary (Options fields or
  parameters, production defaults unchanged),
  XDG isolation helpers, and permission/session/
  export tests wired to run under both binaries.
- No production dispatch path changes; no proto or API
  change; no fleet rollout change in this issue.
- Docs: `CHANGELOG.md` and `README.md` updated for
  the new CI behavior per AGENTS.md.

## Constitution Alignment

- **I. The Owner Decides — PASS.** No new release,
  merge, or gate decision is added. CI only reports;
  the owner still approves releases and the v2-required
  flip is gated on explicit merges of #1102 and #1103.
- **II. Never Lose Work — PASS.** Tests use temp
  XDG dirs and atomic file writes (mode 0600); no
  path touches real user state.
- **III. Fail Closed, and Say Why — PASS.** A missing
  pin, failed download, or bad checksum fails the job
  with its reason; unknown export shapes stay unknown
  as before.
- **IV. One Hub, Many Clients — PASS.** Hub/client
  boundary untouched; CI is hub-internal.
- **V. Least Access — PASS.** Jobs run `contents:
  read` only; no token added; paths and session ids
  stay validated before reaching commands.
- **VI. Tests Prove Behavior — PASS.** Every new
  scenario fails when its line is removed: a missing
  XDG isolation leaks state, a fixed port collides on
  4096, a skipped v2 leg would not gate a pin bump.
