# Design

## Context

See proposal.md for motivation. The current state is:

- `internal/dispatch` already decodes both v1 and v2
  (`dispatch-opencode-compat` from #1102). Fixtures
  for v2 live in `internal/dispatch/testdata/` and are
  pinned at `2.6.7` with SHA256 in `pin.json`.
- `.github/workflows/ci.yml` runs one `test` job
  (`go test -race -shuffle=on ./...`). It does not
  install opencode and does not isolate `XDG_*`.
  `ci-ok` aggregates `scope`, `lint`, `test`, `vuln`,
  `base-coverage`, `gaze-gate`, `structural-gate`.
- `opencode` v1 and v2 both default their embedded
  server to `4096`. Any integration test that starts a
  server on the default would clash when v1 and v2
  legs run on the same runner or in parallel.
- Issue #1104 is part of epic #1105 wave 1b. Two
  sibling issues (#1102 parsing, #1103 confine) land
  before the v2 CI leg becomes required.

Constraints from AGENTS.md and the constitution:

- Clients only talk to the hub; new behavior goes in
  `hub.Backend` with `hubtest.Fake` updated.
- State files are written atomically (temp file then
  rename, mode 0600).
- Tests MUST NOT depend on timing; they MUST use
  channels, not sleeps, and MUST fail when the line
  they cover is removed.
- Polling discipline and GitHub budget apply to CI as
  to the hub.

## Goals / Non-Goals

**Goals:**

- Prove that `session`, `export`, and permission
  confinement work against the exact pinned binaries
  for both majors in CI.
- Keep each version's opencode state isolated via
  `XDG_*` so a v2 write never pollutes v1.
- Remove the fixed-port hazard by making every test
  that starts a server bind to a per-test port.
- Make the v2 gate advisory until #1102 and #1103
  merge, then required, without manual CI edits at
  the flip.
- Make a v2 pin bump a normal PR: changed pin file
  triggers download, SHA check, and the v2 leg.

**Non-Goals:**

- Porting dispatch or plugins to v2 (done in #1102
  and #1103).
- Fleet rollout or container image changes; this
  change is CI and test helpers only.
- Adding new opencode fixtures; existing v2 fixtures
  stay as they are.
- Scanning the pinned opencode binaries for CVEs:
  they are third-party artifacts checksum-verified
  against their official release; Go-code scanning
  stays in the existing `vuln` job. A disclosed
  upstream CVE is handled by rotating the pin
  through the normal pin-bump PR (FR-004); a
  follow-up issue tracks watching upstream
  disclosures (see tasks.md, Workflow follow-up).

## Decisions

### D1 — Pin files stay next to their fixtures

Keep `internal/dispatch/testdata/pin.json` as the v2
pin (already records version, source tarball SHA, and
per-fixture SHA). Add
`internal/dispatch/testdata/pin-v1.json` with the same
shape for the pinned v1 binary. CI reads both via
`jq` or a small Go helper; a bump edits only the pin
file and `CHANGELOG.md`.

Alternative considered: a single
`opencode-pins.json` map. Rejected because it would
churn the existing v2 `pin.json` that fixtures'
integrity test already validates. Two files keep the
existing test unchanged and make diffs obvious.

### D2 — One workflow, matrix job for dispatch

Add a job `dispatch-opencode` with a matrix:

```
opencode: [v1, v2]
  v1: { pin: testdata/pin-v1.json, xdg: /tmp/xdg-v1 }
  v2: { pin: testdata/pin.json,    xdg: /tmp/xdg-v2 }
```

Each leg downloads its tarball from the release
URL named in the pin. The pin's `version` MUST
match `^[0-9]+\.[0-9]+\.[0-9]+$` — anything
else fails the leg before the value reaches a
path or command (a pin bump is a normal PR, so
the field is attacker-controllable). The URL
MUST be HTTPS with no userinfo, an empty or
default port, no query or fragment, and a host
that exactly equals an allowlisted official
opencode release origin (no suffix or subdomain
matching); any other URL fails the leg before
download (an attacker opening a pin-bump PR
controls both URL and SHA, so the checksum alone
binds nothing). The allowlist is an explicit
workflow constant — never derived from the
pin, changed only by a normal PR — whose
initial entries are exactly
`github.com/anomalyco/opencode` for v2
release download URLs (the legacy
`github.com/sst/opencode` path 301s there)
and `registry.npmjs.org` for the official
`opencode-ai` tarball; GitHub itself may
redirect the fetch to its
`release-assets.githubusercontent.com` CDN,
a host-controlled hop that is not a pin
URL. The leg verifies SHA256,
extracts `opencode` to a temp `bin/` dir —
failing closed on entries with absolute paths,
`..` components, or symlinks escaping the
extraction root — and prepends it to `PATH`. The
leg also exports `OPENCODE_TARBALL` with
`OPENCODE_PIN`, its own pin's name, so
`TestPinFixtureIntegrity` re-checks the download
against the leg's own pin only — one leg downloads
one tarball, which can never hash to the other
pin's checksum, so an unscoped check would fail
every leg in CI. Local runs set neither env var
and skip the download check while the committed
fixtures still verify. The `test` job that runs
`go test ./...` keeps its current shape; the matrix
job runs only the dispatch packages that need a
binary (`go test -run TestSession|TestExport|
TestPermission ./internal/dispatch` or the full
package with `-short` excluded where appropriate).

Alternative considered: two separate jobs
`dispatch-v1` and `dispatch-v2`. Matrix is chosen
to share download, setup, and upload steps and to
keep `ci-ok` aggregation to one `needs` entry with
a per-leg result.

Every `uses:` action the job needs MUST be pinned
to a 40-char commit SHA with a version comment,
matching the existing `ci.yml` entries (for
example `actions/checkout@3d3c42e… # v7.0.1`).

### D3 — Isolated XDG directories per leg

Each matrix leg creates four temp dirs and exports:

```
XDG_CONFIG_HOME, XDG_DATA_HOME,
XDG_CACHE_HOME,  XDG_STATE_HOME
```

and `HOME` to the parent temp dir. `opencode`
respects all four; `dewey` and `herdr` tests that
touch user config inherit the same isolation. No
test writes to the runner's real `~/.cache` or
`~/.local`.

Alternative considered: one shared temp `HOME`.
Rejected because v1 and v2 would share
`~/.local/share/opencode` and could corrupt each
other's DB on parallel legs.

### D4 — Per-test port allocation, not fixed 4096

Introduce `freePort(t *testing.T) int` in
`internal/dispatch/testutil`:

- Listens on `127.0.0.1:0`, reads the assigned
  port, closes, returns it.
- If the server bind fails with
  `bind: address in use`, the test retries with
  fresh `freePort` ports until the bind succeeds
  or the test fails, reporting each retry in
  logs and giving up after at most 10 attempts
  by failing with the bind error — a single
  retry cannot close the bind-close race.

Ports and binaries reach the code under test by
explicit injection, never by production code
reading a test global or a test-only env var
(go.md CS-007 forbids mutable package vars;
AP-001/AP-002 prefer Options/parameter
injection):

- The code that starts an opencode server accepts
  the port (and binary) as an Options field or
  parameter carrying today's production defaults;
  production callers pass nothing and keep the
  41000-range TUI default and opencode's 4096.
- Test helper `opencodeEnv(port) []string` builds
  the spawned opencode's child env (for example
  its `OPENCODE_PORT`) from the per-test port; a
  test-only helper MAY read `OPENCODE_BIN` to
  locate the pinned binary and inject it the same
  way — production never reads either.
- `herdr` permission/confinement probes that
  spawn `opencode` take the per-test port through
  the same injection points; two tests on the
  same runner never contend on 4096.
- Tests that previously relied on default 4096 now
  MUST pass an explicit port or they fail closed.
- No `tuiPortOverride` package var: the override
  is a parameter, not a global.

Alternative considered: serialize the v2 leg.
Rejected because future pin bumps would hide
races that users see on real mixed fleets.

### D5 — Advisory-then-required v2 gate

The `dispatch-opencode (v2)` leg uses a lightweight
readiness marker so `ci-ok` can flip without a
workflow edit:

- `.github/workflows/ci.yml` matrix leg `v2` always
  runs and reports its own conclusion: a failing
  v2 leg is a visible failed check on the PR even
  while advisory — that is the "reports without
  blocking" the issue requires.
- `ci-ok` checks a repo flag file
  `.github/dispatch-v2-required` at
  evaluation time: if the flag is absent, a `v2`
  `failure` does not fail `ci-ok`, but `ci-ok`
  MUST emit a warning annotation naming the leg,
  the failing tests, and the advisory reason;
  when the flag appears on `main`, `ci-ok`
  requires `success`.

Initial PRs (this change's implementation) never
add the flag file — its absence keeps `ci-ok`
green even if the v2 binary is temporarily
unavailable. A follow-up PR after #1102/#1103
creates `.github/dispatch-v2-required` on
`main`, flipping the gate; no workflow SHA or
env var changes.

Alternative considered: `continue-on-error: true`
on the job. Rejected because `ci-ok` would need a
hardcoded exception that is easy to forget to
remove, and `continue-on-error` masks failures in
required checks per GitHub's docs.

### D6 — Pin-bump flow stays a normal PR

A pin bump edits `pin.json` or `pin-v1.json` and
updates the `fixtures` map after re-running the
capture script (documented in
`openspec/changes/read-sessions-from-both-opencode-v1-and/proposal.md`).
CI treats a pin-file-only change as code (ship's
`pr-scope.yml` already marks it as `code: true`),
so the dispatch matrix runs automatically. The
integrity test `TestPinFixtureIntegrity` (existing) fails
closed on SHA mismatch, so a bad pin cannot merge.

## Risks / Trade-offs

- [Risk] Downloaded tarball tampering →
  Mitigation: verify SHA256 against the pin file
  and against the upstream `SHA256SUMS`; fail
  closed on mismatch with a clear error.
- [Risk] Runner cache leaks XDG state between legs →
  Mitigation: each leg uses `mktemp -d` dirs; no
  `actions/cache` for opencode state; artifacts
  use `retention-days: 7` only.
- [Risk] Free-port race after close →
  Mitigation: retry with fresh ports until the
  bind succeeds or the test fails (each retry
  logged); tests already use channel sync, not
  sleeps, per AGENTS.md.
- [Risk] `ci-ok` flip forgotten →
  Mitigation: `v2-required` file is the single
  source of truth; a `make ci` local check warns
  when `v2` was `failure` but `ci-ok` counted it
  as skipped.

## Migration Plan

1. Merge #1102 and #1103 (their changes already on
   `main` or in flight).
2. Land this change: pin files, workflow, test
   helpers, `v2-required` flag absent.
3. Add `.github/dispatch-v2-required`
   in a tiny follow-up PR — an owner action:
   merge it only after #1102 and #1103 have
   merged and the v2 leg is green on `main`
   (the flip PR's own v2 check shows its real
   conclusion). `ci-ok` becomes strict. Roll
   back by deleting the file.
4. Future pin bumps: edit pin file, run capture
   script, push; CI validates before merge.

## Open Questions

- Which exact opencode v1 version to pin (latest
  `1.15.x` or the fleet's current `1.14.2`)?
  Default to the version the fleet runs today;
  record it in `pin-v1.json` and update via a
  normal PR when the fleet moves.
- Should the matrix also cover `macos-latest` for
  the dispatch leg, or keep it `ubuntu-latest`
  only to save runner minutes? Start with Ubuntu;
  add macOS when a mac-specific regression is
  observed.
