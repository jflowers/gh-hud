# Spec Delta

## Requirement Numbering

- `dispatch-opencode-ci-FR-001` …
  `dispatch-opencode-ci-FR-004` are allocated by
  this change.
- `dispatch-opencode-ci-FR-005` …
  `dispatch-opencode-ci-FR-040` are reserved for
  future changes of this capability.
- Sibling capabilities: `dispatch-opencode-compat`
  (parsing both majors, #1102) and no other
  existing spec.

## Purpose

Verifies dispatch against pinned OpenCode v1 and v2
binaries in CI with isolated XDG state and per-test
ports, reporting v2 without blocking until its
prerequisites merge.

## ADDED Requirements

### Requirement: Session, export, permission against pins

`dispatch-opencode-ci-FR-001`

CI MUST run the dispatch session, export, and
permission tests against the pinned OpenCode v1
and v2 binaries. The `dispatch-opencode` job
MUST grant only `permissions: contents: read`
and MUST NOT hold or use a write token. Each
matrix leg MUST use its own
`XDG_CONFIG_HOME`, `XDG_DATA_HOME`,
`XDG_CACHE_HOME`, and `XDG_STATE_HOME`
directories. The pin files
(`internal/dispatch/testdata/pin.json` for v2 and
`internal/dispatch/testdata/pin-v1.json` for v1)
MUST name the version, source tarball URL, and
SHA256, and MUST record a SHA256 for each
fixture they cover. The `version` MUST match
`^[0-9]+\.[0-9]+\.[0-9]+$`, and CI MUST fail
closed on any other value before it reaches a
path or command. The source URL MUST be HTTPS
with no userinfo, an empty or default port, no
query or fragment, and a host that exactly
equals an entry in the workflow's allowlist of
official opencode release origins (no suffix or
subdomain matching). That allowlist is an
explicit workflow constant whose initial
entries are exactly
`github.com/anomalyco/opencode` for v2
release download URLs and `registry.npmjs.org`
for the official `opencode-ai` tarball.
GitHub redirects the fetch to its own
`release-assets.githubusercontent.com` CDN —
a GitHub-controlled hop that is not a pin
URL. CI MUST fail closed on any pinned URL
outside the allowlist before download, MUST
NOT derive the allowlist from the pin, and
the allowlist itself changes only through a
normal PR.
Every SHA256 field — the binary checksum and
each fixture SHA — MUST match
`^[a-f0-9]{64}$`, and CI and the pin integrity
test MUST fail closed on any other value before
download or validation runs. CI MUST verify the
binary checksum before use, and the pin
integrity test MUST validate every fixture SHA
against its pin file, failing closed on
mismatch. A download that times out or writes
partially MUST fail the leg with its reason
rather than proceeding to checksum
comparison: the fetch is a single
`curl --fail --location --max-time 300`
attempt with no automatic retry, and on any
failure the partial file is removed before
the leg fails, so no later step can checksum
a truncated artifact.

#### Scenario: v1 leg exercises dispatch

- **GIVEN** the pinned v1 binary is installed
  with its four `XDG_*` dirs set to temp
  directories
- **WHEN** the `go test` for
  `internal/dispatch` runs the session, export,
  and permission tests
- **THEN** the tests pass against v1's session
  list, export, and `OPENCODE_PERMISSION`
  confinement

#### Scenario: v2 leg exercises dispatch

- **GIVEN** the pinned v2 binary is installed
  with its four `XDG_*` dirs set to separate
  temp directories
- **WHEN** the same `go test` runs
- **THEN** the tests pass against v2's session
  list, export, and confinement

#### Scenario: XDG isolation prevents leak

- **GIVEN** v1 and v2 legs run with distinct
  `XDG_*` dirs
- **WHEN** v2 creates a session and v1 lists
  sessions
- **THEN** v1's listing does not include v2's
  session and vice versa

#### Scenario: Bad pin fails closed

- **GIVEN** a pin file with a mismatched SHA256
- **WHEN** CI attempts to download the binary
- **THEN** the job fails with an error naming
  the checksum mismatch and no test runs on
  the bad binary

#### Scenario: Pin URL outside the allowlist fails closed

- **GIVEN** a pin file whose source URL is not
  HTTPS or not on the allowlisted official
  opencode release origin
- **WHEN** CI resolves the pin
- **THEN** the job fails before any download
  and no test runs

#### Scenario: Traversal entries fail extraction

- **GIVEN** a downloaded tarball whose entries
  include an absolute path, a `..` component,
  or a symlink escaping the extraction root
- **WHEN** CI extracts the binary
- **THEN** extraction fails closed and no file
  is written outside the extraction directory

### Requirement: Tests that start a server use a per-test port

`dispatch-opencode-ci-FR-002`

Every test that starts an opencode server MUST set
its own port explicitly. The implementation MUST
provide a `freePort` helper that binds
`127.0.0.1:0` to obtain a free port, and a test
whose server bind fails with `address in use`
MUST retry with fresh `freePort` ports until the
bind succeeds or the test fails, reporting each
retry in logs and giving up after at most 10
attempts by failing the test with the bind
error. Production code MUST keep its
default (4096 for opencode, 41000-range for TUI)
when no override is given. Two such tests MUST be
able to run concurrently on the same runner
without a bind conflict.

#### Scenario: Per-test port avoids 4096 clash

- **GIVEN** two tests each obtain a port via
  `freePort` and start an opencode server on
  that port
- **WHEN** both start concurrently
- **THEN** both bind successfully and neither
  attempts to bind `4096`

#### Scenario: Default unchanged in production

- **GIVEN** no port or binary override is
  injected
- **WHEN** dispatch runs outside tests
- **THEN** it uses the existing defaults
  (`4096` for opencode where applicable and
  `41000`-`49000` for TUI), and production
  code never read a test-only env var to
  decide

#### Scenario: Port helper retries on collision

- **GIVEN** a port returned by `freePort` is
  taken before use
- **WHEN** the test attempts to listen and the
  bind fails with `address in use`
- **THEN** it retries with fresh ports (at
  most 10 attempts) until the bind succeeds,
  reports each retry in logs, and fails the
  test naming the bind error when the attempts
  are exhausted

### Requirement: v2 reports advisory until prereqs merge

`dispatch-opencode-ci-FR-003`

CI MUST run the v2 leg and report its status on
every PR, but `ci-ok` MUST NOT require its
`success` until #1102 and #1103 have merged. The
`dispatch-opencode (v2)` check itself MUST carry
its real conclusion: a failing v2 leg MUST be a
visible failed check on the PR even while
advisory, never green-washed. While the
requirement flag is absent, `ci-ok` MUST treat a
v2 `failure` as advisory and MUST emit a warning
annotation naming the leg, the failing tests,
and that v2 was advisory because the flag is
absent. The presence of
`.github/dispatch-v2-required` on
`main` MUST mark the v2 leg as required. Merging
#1102 and #1103 and adding the flag file MUST
flip the gate without a workflow edit. The
follow-up PR that adds the flag file is an owner
action: it MUST NOT be merged until #1102 and
#1103 have merged and the v2 leg is green on
`main` — its own v2 check carries the real
conclusion for the owner to inspect.

#### Scenario: Advisory before prerequisites

- **GIVEN** `.github/dispatch-v2-required` is
  absent on `main`
- **WHEN** the v2 leg fails
- **THEN** `ci-ok` passes with a warning
  annotation naming the leg, the failing tests,
  and the advisory reason, and the
  `dispatch-opencode (v2)` check itself shows
  the failure

#### Scenario: Required after prerequisites

- **GIVEN** `.github/dispatch-v2-required`
  exists on `main`
- **WHEN** the v2 leg fails
- **THEN** `ci-ok` fails and the PR is blocked

#### Scenario: Flip PR carries the v2 signal

- **GIVEN** a follow-up PR that adds
  `.github/dispatch-v2-required` while the
  sentinel is still absent
- **WHEN** CI runs on that PR
- **THEN** the `dispatch-opencode (v2)` check
  shows its real conclusion, and the owner
  merges the flip only when it is green and
  #1102 and #1103 have merged

#### Scenario: v2 always reports

- **GIVEN** any PR (code or pin bump)
- **WHEN** CI runs
- **THEN** the v2 leg appears in checks with
  its real conclusion visible (a failure shows
  as failed) even when advisory

### Requirement: Pin bump is a normal PR checked by the v2 job

`dispatch-opencode-ci-FR-004`

A PR that edits only a pin file
(`pin.json` or `pin-v1.json`) MUST be
considered code by `pr-scope.yml` and MUST
trigger the dispatch matrix. The pin-bump PR
MUST update fixtures and their SHA entries via
the documented capture flow, and CI MUST verify
the new pin's SHA before running the v2 leg.

#### Scenario: Pin-only change triggers v2 leg

- **GIVEN** a PR that edits only
  `internal/dispatch/testdata/pin.json`
- **WHEN** `scope` evaluates the change
- **THEN** `code` is `true` and the
  `dispatch-opencode` matrix runs

#### Scenario: Pin bump validated end-to-end

- **GIVEN** a PR that bumps v2 from `2.6.7`
  to `2.7.0` with a correct SHA and refreshed
  fixtures
- **WHEN** CI runs the v2 leg
- **THEN** the dispatch tests pass against the
  new binary and the PR is mergeable

## MODIFIED Requirements

None — this is a new capability.

## REMOVED Requirements

None — no requirement is removed by this
change.
