# Tasks

## 1. Pins and download plumbing

- [x] 1.1 Create `internal/dispatch/testdata/pin-v1.json`
  mirroring `pin.json` shape (version, source tarball
  URL, SHA256, per-fixture SHAs) for the fleet's
  current v1 (e.g. `1.14.2`); verify with
  `jq . internal/dispatch/testdata/pin-v1.json` and
  `go test -run TestPin ./internal/dispatch -count=1`.

- [x] 1.2 Extend the pin integrity test
  (`TestV2FixtureIntegrity` in
  `internal/dispatch/opencodev2_test.go`),
  renaming it `TestPinFixtureIntegrity` to cover
  both pins: checks that SHA256 matches the
  on-disk binary and that fixture SHAs match
  `pin*.json`; verify by corrupting a SHA and
  seeing the test fail.

- [x] 1.3 Add download/verify helper for CI as
  inline `run:` steps in `ci.yml`, matching
  design D2: validate the pin's `version`
  against `^[0-9]+\.[0-9]+\.[0-9]+$` and the
  source URL against the allowlisted official
  opencode release origin (HTTPS, no userinfo,
  default port, no query or fragment, exact host
  match), failing
  closed on either before the values reach a
  path or command; validate every SHA256 field
  against `^[a-f0-9]{64}$`, failing closed
  otherwise; fetch the tarball once with
  `curl --fail --location --max-time 300`
  (no automatic retry), removing the partial
  file before the leg fails on expiry, a
  non-2xx, or a partial write; `sha256sum -c`,
  extract `opencode` to
  `$RUNNER_TEMP/opencode-<version>/bin`, failing
  closed on entries with absolute paths, `..`
  components, or symlinks escaping the extraction
  root; verify by running the helper locally
  against both pins and confirming
  `opencode --version` prints the pinned version.

  **Checkpoint:** `go test -run TestPin
  ./internal/dispatch -count=1` must pass before
  Phase 2.

## 2. CI workflow — matrix and ci-ok gate

- [x] 2.1 Add job `dispatch-opencode` to
  `.github/workflows/ci.yml` with
  `strategy.matrix: opencode: [v1, v2]`,
  granting only `permissions: contents: read`
  (no write token); every
  `uses:` action MUST be pinned to a 40-char
  commit SHA with a version comment, matching the
  existing `ci.yml` entries; each leg
  sets its own `XDG_*` temp dirs (`mktemp -d`),
  downloads its pinned binary via 1.3, prepends its
  `bin/` to `PATH`, and runs
  `go test -race -shuffle=on \
  -run 'TestSession|TestExport|TestPermission' \
  ./internal/dispatch`;
  verify with `actionlint` and a local `act` dry-run
  or by pushing to a throwaway branch and reading
  the job logs.

- [x] 2.2 Make the `v2` leg report advisory until
  prerequisites merge: keep the
  `dispatch-opencode (v2)` check's own conclusion
  visible (a failing leg shows as failed), and add
  the `.github/dispatch-v2-required`
  sentinel check in `ci-ok` (if file absent on
  `main`, a `v2` `failure` does not fail `ci-ok`
  but MUST emit a warning annotation naming the
  leg, the failing tests, and the advisory
  reason; if present, require `success`); verify
  by simulating both states in `ci.yml` with
  `needs.dispatch-opencode.result` and confirming
  the `ci-ok` script logic.

- [x] 2.3 Ensure a pin-bump PR triggers the matrix:
  confirm `jflowers/ship` `pr-scope.yml` marks
  `internal/dispatch/testdata/pin*.json` as `code`
  (`true`); if not, add an explicit path override
  in `ci.yml` `scope` inputs; verify by opening a
  draft PR that touches only `pin.json` and seeing
  the dispatch job appear.

  **Checkpoint:** `actionlint` on
  `.github/workflows/ci.yml` must pass before
  Phase 3.

## 3. Test helpers — XDG isolation and per-test ports

- [x] 3.1 Add `internal/dispatch/testutil/port.go`
  with `FreePort(t *testing.T) int` (bind
  `127.0.0.1:0`, return port, close) and
  `OpencodePortEnv(port int) string`; include a
  bounded retry helper that, on
  `bind: address in use`, retries with fresh
  `FreePort` ports until the bind succeeds or the
  test fails (at most 10 attempts, then fail
  naming the bind error), reporting each retry
  in logs; verify
  with a test that starts two listeners on two
  `FreePort` values and asserts both bind without
  `4096` usage, plus a mutation check that the old
  fixed-port code (hard-coded `4096`) would fail
  the test and the new helper passes.

- [x] 3.2 Add `internal/dispatch/testutil/xdg.go`
  with `IsolatedXDG(t *testing.T) func()` that
  creates temp `XDG_CONFIG_HOME`,
  `XDG_DATA_HOME`, `XDG_CACHE_HOME`,
  `XDG_STATE_HOME` plus isolated `HOME`, sets
  env, and returns a cleanup that restores and
  removes; verify with a test that writes a file
  under the isolated XDG and asserts the real
  `~/.config` is untouched.

- [x] 3.3 Add injection points for the opencode
  binary and port: the binary-injection
  surface is the `d.ocLocal` probe field in
  `internal/dispatch/ocversion.go` (what
  `opencodeVersion` calls), and the per-test
  server-starting helper this change adds
  accepts the port and binary as Options fields
  or parameters (production defaults unchanged),
  with no `tuiPortOverride` package var and no
  production read of test-only env; a testutil
  helper MAY read `OPENCODE_BIN` to locate the
  pinned binary and inject it through those
  points; verify by injecting a fake binary and
  confirming `opencodeVersion` uses it.

- [x] 3.4 Production defaults remain intact: add
  a test that without any env var, `tuiPort()`
  in `internal/dispatch/tui.go` stays in
  `41000-49000` and opencode server defaults
  stay `4096`; verify the test fails if the
  helper accidentally changes the default.

  **Checkpoint:** `go test ./internal/dispatch/...
  -count=1` must pass before Phase 4.

## 4. Wire dispatch tests to pinned binaries

- [x] 4.1 Wire session tests (`TestVersionAtUse`,
  `TestSessionList`, `TestFindSession` in
  `internal/dispatch/dispatch_test.go` and
  `ocversion_test.go`) to run under both binaries
  via `IsolatedXDG` and `FreePort`; verify with
  `go test -run TestSessionList -count=1` while
  `PATH` points to each pinned binary and XDG
  isolation is on.

- [x] 4.2 Wire export tests (`TestJudgeSession`,
  `TestParseExport`, `TestUnknownShape` in
  `internal/dispatch/finish_test.go`) to use the
  per-leg binary for `opencode export` stubs or
  real exports; verify that a v2 export fixture
  still decodes and that a v1 fixture is unchanged
  when run under each binary.

- [x] 4.3 Wire permission/confinement tests
  (`TestDispatchPermission`, `TestHerdrPaneReady`
  in `internal/dispatch/herdr_test.go`) to set
  per-test port via `FreePort` and `XDG`
  isolation; add a v2-specific assertion that
  `OPENCODE_PERMISSION` denies `../` outside the
  checkout using the real v2 binary; verify the
  test fails if `permission` is removed.

  **Checkpoint:** `go test -race -shuffle=on
  ./internal/dispatch` must pass under both
  pinned binaries before Phase 5.

## 5. Documentation, changelog, and final verification

- [x] 5.1 Update `CHANGELOG.md` `[Unreleased]` and
  `README.md` (CI section) to describe the new
  `dispatch-opencode` matrix, advisory-then-required
  flip via `v2-required`, and pin-bump flow;
  verify with `make fmt` and a markdown lint.

- [x] 5.2 Run `make ci` locally (tidy, proto-check,
  lint, test, vuln) and run the new dispatch matrix
  locally by pointing `PATH` at each pinned binary
  with isolated XDG dirs; verify `go test -race
  -shuffle=on ./internal/dispatch` passes for
  both legs and `ci-ok` logic treats v2 as
  advisory when `v2-required` is absent.

  **Checkpoint:** `make ci` must pass before the
  change is review-ready.

## Workflow follow-up

- Archive the change after review with `openspec archive`.
- After #1102 and #1103 merge, add
  `.github/dispatch-v2-required` in a
  follow-up PR to make the v2 leg required.
- File a follow-up issue to watch upstream opencode
  CVE disclosures and rotate the pins through the
  normal pin-bump PR (FR-004) when one lands; no
  automated feed in this change.
- Next spec revision: forbid fixture-map keys with
  absolute paths, `..` components, or symlinks
  escaping `internal/dispatch/testdata` in FR-001
  (advisory from review iteration 4).
- Next spec revision: restate the 40-char
  SHA-pinned `uses:` rule as an FR for spec-level
  traceability (advisory from review iteration 4).
