# Tasks

## 1. Pin v2 binary and harness probe

- [x] 1.1 Pin the v2 binary version and record
      it in PR metadata and
      `internal/dispatch/testdata/pin-v2-confinement.json`
      (version, commit or SHA256, each
      fixture's SHA256) — a new file
      namespaced to this change, not the
      sibling change's `pin.json` — and verify
      `go test ./internal/dispatch
      -run TestV2Pin` passes and drifts when a
      fixture checksum no longer matches.

- [x] 1.2 Implement v2 confinement probe in
      `internal/dispatch/herdr.go` that runs
      the pinned binary with an external path
      and asserts deny for primary agent and
      for a subagent-initiated tool call, and
      verify
      `go test ./internal/dispatch
      -run TestV2ConfinementProbe` passes
      against the real v2 binary and fails
      when the binary is absent without
      altering v1 behaviour.

- [x] 1.3 Make every path that supplies the
      pinned v2 binary verify it first:
      fetch over HTTPS only, check the pinned
      SHA256 before the binary executes, and
      refuse execution on a mismatch or an
      unverifiable checksum with a
      FR-007-redacted reason, and verify
      `go test ./internal/dispatch
      -run TestV2PinRefusesTamperedBinary`
      passes: a tampered fixture never runs
      and the refusal names the mismatch
      (FR-010).

- Phase 1 checkpoint: `go test
  ./internal/dispatch` is green before
  phase 2 starts.

## 2. v2 permission and new-tool policy

- [x] 2.1 Add version-dispatched permission
      export in `internal/dispatch/herdr.go`
      (`v2PermissionExport`, branched on major
      via `ocversion.go`) that exports the v2
      equivalent when `OPENCODE_PERMISSION` is
      not honoured, verifies it in-pane before
      `agent start`, and subagents inherit via
      instructions, and verify
      `go test ./internal/dispatch
      -run TestV2PermissionExport` proves
      external-path deny on v2 and v1
      `OPENCODE_PERMISSION` export is
      unchanged.

- [x] 2.2 Add explicit allow or deny for each
      new v2 tool — session, worktree,
      `opencode_api`, `execute` — rendered
      into the v2 permission payload in
      `internal/dispatch/herdr.go`
      (or `v2policy.go`) with unknown tools
      failing closed, and verify
      `go test ./internal/dispatch
      -run TestV2ToolPolicy` shows each tool's
      decision and that an unlisted tool is
      denied.

- [x] 2.3 Branch `agentsetup.go`
      `paneExports()` and `localEnv()` by major
      so `OPENCODE_CONFIG_CONTENT`,
      `OPENCODE_CONFIG_DIR`, and
      `OPENCODE_DISABLE_PROJECT_CONFIG` use
      their v2 equivalents for dispatch panes,
      with probe that the agent loads the
      expected instructions, and verify
      `go test ./internal/dispatch
      -run TestV2AgentSetup` passes for v2,
      that the legacy config env is absent
      when v2 honours both mechanisms, and v1
      setup is unchanged.

- [x] 2.4 Apply the same v2 config mapping in
      `internal/dispatch/supervisor_run.go`
      for supervisor runs and verify
      `go test ./internal/dispatch
      -run TestV2SupervisorConfig` loads the
      supervisor agent via the v2 config dir
      and respects the v2 project-config flag.

- [x] 2.5 Exercise FR-001's traversal and
      symlink escapes against the real pinned
      v2 binary: a checkout-internal symlink
      that resolves outside the checkout and a
      `..`-traversal path are both denied for
      primary agent and subagent, and verify
      `go test ./internal/dispatch
      -run TestV2TraversalSymlinkDenied`
      passes against the real binary and fails
      when the deny rule is removed.

- Phase 2 checkpoint: `go test
  ./internal/dispatch` is green before
  phase 3 starts.

## 3. Headless, TUI, attach and transcript on v2

- [x] 3.1 Branch headless and TUI launch in
      `internal/dispatch/tui.go`
      (`agentArgs`, `tuiReadyScript`,
      `tuiStartCommand`) for v2 server flags
      and readiness, and make attach and
      transcript (`exportSession`,
      `findSession`) work on v2 exports, and
      verify headless, TUI, attach, and
      transcript each work on the pinned v2
      binary via
      `go test ./internal/dispatch -run TestV2TUIHeadlessAttach`,
      that the v2 server binds `127.0.0.1` on
      the v1-chosen port and refuses
      unauthenticated and wrong-credential
      requests, and that a headless startup
      failure and a TUI readiness refusal each
      resolve as a failed terminal outcome with
      the reason surfaced (FR-005).

- [x] 3.2 Add version-aware completion so a
      v2 run is finished only with its
      subagents: `observeAgents` /
      `tuiPhaseOf` in `internal/dispatch/tui.go`
      and headless completion in
      `internal/dispatch/finish.go` check
      `subagentsActive` via `sessionTree` or v2
      subagent API, not pane idle alone
      (herdrdev/herdr#4511); validate the
      orphan bound at setup (zero, negative,
      or above the 24-hour cap refuses the
      dispatch, unset uses 30 minutes); and
      serialize the liveness check, subagent
      spawn, and reap under one lock so a pane
      closed between check and reap resolves
      as terminal, not orphan, and verify
      `go test ./internal/dispatch
      -run TestV2RunFinishesWithSubagents`
      keeps an idle pane live while its child
      runs, marks it finished after, shows a
      hung child orphaned once the bound
      elapses with cancellation propagated and
      the primary agent's recorded work
      preserved, and refuses an invalid bound
      (FR-008).

- Phase 3 checkpoint: `go test
  ./internal/dispatch` is green before
  phase 4 starts.

## 4. Refuse dispatch when confinement unavailable

- [x] 4.1 Make dispatch refuse before start
      when confinement cannot be set up on the
      target machine, returning a typed error
      with the probe reason, and verify
      `go test ./internal/dispatch
      -run TestV2DispatchRefusedWhenUnconfined`
      shows no pane started, the error
      contains the reason, and the reason
      carries no absolute host path, home
      directory, or hostname.

- Phase 4 checkpoint: `go test
  ./internal/dispatch` is green before
  phase 5 starts.

## 5. Integration and v1 preservation

- [x] 5.1 Run integration coverage proving v2
      confinement for agent and subagent via
      the real v2 binary and full v1
      regression: verify `go test
      -race -shuffle=on ./internal/dispatch`
      and the integration tests in 2.x-4.x
      pass together, and no existing v1 fixture
      was edited.

- [x] 5.2 Update README.md's dispatch
      documentation with the v2 note
      (confinement probe, refuse-dispatch
      reason, new-tool policy) and add the
      CHANGELOG.md `[Unreleased]` entry, in
      the same PR as the behavior change; the
      phase cannot close without them.

- Phase 5 checkpoint: `go test -race
  -shuffle=on ./internal/dispatch` is green
  and README.md and CHANGELOG.md carry the
  v2 entries; the phase closes the change.

## Workflow follow-up

- Verify `make ci` and `make test` are clean
  on v1.
- Pin the v2 version in the PR description.
- Fleet plugin pins unchanged; rollout waits
  for epic #1105 trial gate.
