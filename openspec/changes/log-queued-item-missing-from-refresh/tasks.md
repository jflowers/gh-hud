# Tasks

## 1. Foundation — diagnostic state and hub→dispatcher wiring

- [x] 1.1 Add in-memory diagnostic state to `internal/dispatch/dispatch.go`:
  `lastRefreshErrors []model.SectionError`,
  `lastRefreshCutShort []model.SectionCut`, and
  `queueMissingLogged map[string]bool` (key = `QueueEntry.key()`,
  collision-safe because task names are menu-validated and refs
  are validated `owner/repo#N` — neither contains `|`),
  guarded by `Dispatcher.mu` (FR-006), plus
  `RecordRefreshDiagnostics` setter that stores a defensive copy
  of the last `FetchResult.Errors` / `CutShort`;
  verify `go vet ./internal/dispatch` and `make build` pass.
- [x] 1.2 Wire `internal/hub/hub.go:Hub.fetch` and
  `internal/hub/hub.go:Hub.autoPass` to call
  `Dispatcher.RecordRefreshDiagnostics` with the just-fetched
  `res.Errors` / `res.CutShort` before publishing and before
  `AutoDispatch`; the method joins `internal/hub`'s `Dispatcher`
  interface (`internal/hub/hub.go`), so update the hub tests'
  `fakeDisp` with a no-op/records
  implementation, per AGENTS.md's interface+fakes sync rule
  (`internal/hub/hubtest/fake.go` implements `hub.Backend`
  only and never sits in `Options.Dispatcher`, so it is out of
  scope for this interface); add a
  no-op seam for tests where dispatcher is
  absent; verify `go test ./internal/hub -run TestRefresh -count=1`
  still passes and `go vet ./...` passes.
- [x] 1.3 Checkpoint: `go test -race -shuffle=on ./internal/dispatch
  ./internal/hub` and `go vet ./...` pass before Phase 2 starts.

## 2. Hub diagnostics logging (FR-001, FR-002)

- [x] 2.1 Implement hub fetch logging in `internal/hub/hub.go:fetch`:
  when `res.Errors` non-empty log once per fetch via `h.opts.Logf`
  each entry as `refresh section %q failed: %v`; when
  `res.CutShort` non-empty log each as
  `refresh section %q cut short: shown %d total %d`; empty slices
  emit nothing; render both forms and the dispatcher's cause
  suffix (task 4.2) from one shared formatter (design D6:
  `model.FormatDiagnostics` in `internal/model`), sanitizing
  section names and error text to a single line and capping
  them at 512 bytes with a visible marker (FR-001, `logSafe`
  pattern);
  verify by reading the touched code path.
- [x] 2.2 Add hub unit tests in `internal/hub/hub_test.go` (or
  `internal/hub/fetch_test.go`): `TestHubFetch_LogsSectionErrors`,
  `TestHubFetch_LogsCutShort`, `TestHubFetch_NoDiagnosticsNoLog`,
  and `TestHubFetch_TwoFailuresBothLogged` using the existing
  `logLines` / `fakeDisp` seam from
  `internal/hub/dispatch_log_test.go`; verify each test fails
  without the log and passes with it via `go test -run TestHubFetch
  ./internal/hub`.
- [x] 2.3 Checkpoint: `go test -race -shuffle=on ./internal/hub` and
  `go vet ./internal/hub` pass; no `make ci` regressions.

## 3. Dispatcher queued-missing edge (FR-003)

- [x] 3.1 Implement edge-triggered missing log in the queued branch
  of `internal/dispatch/dispatch.go:AutoDispatch`: when
  `row.Missing == true` and its `key` is not in
  `queueMissingLogged`, log
  `queued <task> <ref> missing: not in the latest refresh`
  (plus the FR-005 cause suffix from the stored diagnostics when
  present) via `Dispatcher.logger()` and add
  the key; when already in the map emit nothing; verify by reading
  the code.
- [x] 3.2 Add dispatcher tests in `internal/dispatch/queue_test.go`
  and `internal/dispatch/dispatch_test.go`:
  `TestAutoDispatch_QueuedMissingLogsOnce`,
  `TestAutoDispatch_QueuedMissingNotEveryPass`,
  `TestAutoDispatch_QueuedMissingOnlyMissingEntry` (two queued
  entries, only the absent one logs); each test queues an item,
  runs two `AutoDispatch` passes with a fixture `[]model.Item`
  that omits its ref, and asserts exactly one vs zero lines via a
  `logf` capture; verify `go test -run TestAutoDispatch_QueuedMissing
  ./internal/dispatch` fails without the change and passes with it.
- [x] 3.3 Handle `Expires != 0` (hand-started) entries: the same
  edge log applies before the `continue` in the queued branch
  (design D4); verify with
  `TestAutoDispatch_QueuedMissing_HandStarted` that a missing
  hand-started entry also logs once.
- [x] 3.4 Checkpoint: `go test -race -shuffle=on ./internal/dispatch`
  passes; `gofmt -l` lists nothing.

## 4. Return, removal, cause and docs (FR-004, FR-005)

- [x] 4.1 Implement return and removal logging: on
  `row.Missing == false` and key in map log
  `queued <task> <ref> back in refresh` once and delete the key;
  on every queue removal path while key is present log once that
  the queued item left —
  `internal/dispatch/dispatch.go:queueStarted` (via
  `startQueued`), `internal/dispatch/queue.go:Unqueue` (which
  also covers the hand-start expiry path: `Hub.giveUp` routes
  through `Dispatcher.Unqueue`, `internal/hub/start.go`), and
  `TryQueued` success — guarded by `mu` so a second path sees
  deleted and emits nothing; verify by reading each call site.
- [x] 4.2 Implement cause suffix in
  `internal/dispatch/dispatch.go` from `lastRefreshErrors` /
  `lastRefreshCutShort`: when non-empty on transition into missing,
  append ` (refresh: <section> failed, <section> cut short
  <shown>/<total>)` to the same line, rendering via the shared
  formatter (design D6) with the `refresh:` prefix marking the
  cause as correlational context; when empty emit no suffix;
  add `TestAutoDispatch_QueuedMissing_WithCause` and
  `TestAutoDispatch_QueuedMissing_NoCause` in
  `internal/dispatch/dispatch_test.go` that seed diagnostics via
  `RecordRefreshDiagnostics` and assert the suffix present vs
  absent; verify both fail without suffix and pass with it.
- [x] 4.3 Add integration coverage in `internal/hub/hub_test.go`:
  `TestQueuedMissing_EndToEnd` that queues an item, runs a fetch
  whose `Errors`/`CutShort` are non-empty (hub diagnostics line),
  drives three auto passes without the item then one with it, and
  asserts exactly one missing line (with cause), zero on the next
  two missing passes, one hub diagnostics line, and one back-in
  line; verify `go test -run TestQueuedMissing_EndToEnd ./...`
  passes.
- [x] 4.4 Document in `README.md` (dispatch/queue section) and
  `CHANGELOG.md` `[Unreleased]` the new log lines and cause
  wording; verify `make fmt` (gofmt, goimports) lists nothing and
  `make proto` is unaffected.
- [x] 4.5 Checkpoint: `go test -race -shuffle=on ./internal/dispatch
  ./internal/hub` passes before Phase 5 starts.

## 5. Final verification

- [x] 5.1 Run `make ci` (tidy, proto-check, lint, test, vuln) and
  verify every package passes with the new tests; coverage floor in
  `ci.yml` is not lowered and no `//nolint` is added.
- [x] 5.2 Run `make build` and manual smoke: start `gh-hud serve`
  with a test config, queue an issue with `gh-hud enqueue`,
  observe one missing log line on the first pass without it and
  one back-in line after reintroducing it.

## Workflow follow-up

- Archive the change after the project's review requirements are
  satisfied (`openspec archive log-queued-item-missing-from-refresh`).
- `/uf.finale` reads `originating_issue: 902` from `.openspec.yaml`
  and threads `Closes #902` into the PR body.
