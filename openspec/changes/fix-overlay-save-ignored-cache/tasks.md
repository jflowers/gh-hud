# Tasks

## 1. Regression and guard tests (red first)

- [x] 1.1 Add `TestOverlaySave_IgnoredCache` to
  `internal/dispatch/overlay_actions_test.go`: a standalone
  upstream whose first commit carries a `.gitignore` covering
  `.uf/dewey/cache/` (so the ignore rule is not itself work),
  cloned as an overlay under a temp ghws root, holding an
  untracked `.uf/dewey/cache/` file plus a real edit; run
  `CheckoutSave` with `fakeGH`. First verify it fails on the
  current code with the documented `commit failed` (the #298
  repro), then leave its assertions in the fixed form: the save
  succeeds, the `wip/` branch on origin carries the edit but not
  the cache, the draft PR opens, the overlay is back on its
  default branch at the remote's tip, and the cache file remains
  on disk untouched.
- [x] 1.2 Add `TestOverlaySave_ExcludesDeweyPaths` (same file):
  an overlay with uncommitted work plus an untracked learning,
  tracked cache churn, and a `.uf/dewey/gh-hud-reindex.pid` file
  — none of them ignored, so this passes today and pins the
  exclusion set through the construct swap. Verify the saved
  `wip/` branch carries the work and none of the three's changes
  (tracked cache content stays at its committed baseline), and
  all three remain on disk after the save (spec scenario
  "Exclusions alongside real work"; the existing `TestOverlaySave`
  keeps covering the no-excluded-paths case).
- [x] 1.3 Add `TestUpkeepBackup_IgnoredCache` to
  `internal/dispatch/upkeep_backup_test.go`: `forkTest` +
  `leaveWork`, then commit a `.gitignore` covering the cache on
  the run's branch (part of the leftover work) and drop in an
  untracked cache file. Verify the backup branch on the fork
  carries the work and not the cache — this passes today (the
  old code ignores `git add`'s status) and pins the behavior
  through the construct swap.
- [x] 1.4 Add `TestUpkeepBackup_AddFails` (same file): a mode-0
  unreadable file among the leftovers, skipped with `t.Skip` when
  `os.Geteuid()` is 0. Verify it fails on the current code — the
  backup silently pushes a partial staging — and after the fix
  asserts a `BK err` outcome, the checkout back on its branch
  with its work, and no `wip/` branch pushed to the fork.
- [x] 1.5 Add `TestOverlaySave_AddFails` to
  `internal/dispatch/overlay_actions_test.go`: a mode-0
  unreadable file among the overlay's leftover work, skipped with
  `t.Skip` when `os.Geteuid()` is 0 — the overlay counterpart of
  1.4, covering FR-003's scenario "Staging fails mid-save".
  Verify it fails on the current code, then after the fix asserts
  the save reports its staging failure and the overlay is exactly
  as it was: no `wip/` branch on origin, the branch pointer
  unmoved, and the work and the mode-0 file still on disk.

## 2. The staging construct

- [x] 2.1 Add the shared staging fragment helper
  (`stageAllBut(paths ...string) string`) to
  `internal/dispatch`, in `learnings.go` beside `learningsDir`,
  `deweyCacheDir`, and `churnGrep` (the existing shared
  script-fragment home), emitting the D2 construct — stage all,
  tolerate the unstage step's own noise, then fail if any
  excluded path remains staged — and shell-quoting each path
  with the existing `q()`/`shellQuote` convention (Constitution
  V: quoting is structural, never contingent on the constants'
  current values). Give it GoDoc citing #298 (an `:(exclude)`
  pathspec naming an ignored path makes `git add` fail) and the
  guarded chaining (design.md D2). Verify with `go build ./...`
  and `go vet ./...`.
- [x] 2.2 [P] Rewire `overlaySaveScript`
  (`internal/dispatch/overlay_actions.go`) to build its
  scratch-index staging with the helper — stage everything,
  unstage learnings, cache, and the reindex pid, then verify no
  residue — keeping the
  `c=$(...) || { echo 'commit failed' >&2; exit 1; }` contract
  byte-for-byte in effect. Verify `TestOverlaySave`,
  `TestOverlaySave_IgnoredCache`,
  `TestOverlaySave_ExcludesDeweyPaths`, and
  `TestOverlaySave_AddFails` pass.
- [x] 2.3 [P] Rewire `backupScript`
  (`internal/dispatch/upkeep_backup.go`) with the same helper —
  stage everything, unstage learnings and cache, verify no
  residue — and check the staging construct's exit status for the
  first time, following the file's error convention: capture
  stderr, run `undo`, print `BK err add: ...`, exit, so no
  partial staging or exclusion violation is ever pushed. Verify
  `TestUpkeepBackup_IgnoredCache` and `TestUpkeepBackup_AddFails`
  pass and the existing backup tests
  (`TestUpkeepBacksUpLeftovers`,
  `TestUpkeepBackupPushFailureChangesNothing`,
  `TestUpkeepBackupReport`) are unaffected.

## 3. Verification

- [x] 3.1 Run the suite as CI does —
  `go test -race -shuffle=on -coverprofile=coverage.out
  -covermode=atomic ./...` — and verify every test passes,
  including the five new ones.
- [x] 3.2 Verify formatting and imports on every touched file:
  `gofmt -l` and `goimports -l` list nothing (CS-001/CS-002).
- [x] 3.3 Verify constitution alignment for this change
  (proposal's section): the helper's GoDoc starts with its name
  (CS-004/DR-001); the new tests assert specific expected values
  — branch contents, file presence and absence — not just
  `err == nil` (TC-009) on `t.TempDir` fixtures (TC-004); and the
  fix commit follows Conventional Commits as `fix(dispatch): ...`
  (DR-005).

## Workflow follow-up

- After implementation and review, archive the change
  (`/opsx-archive`) once the project's review requirements are
  satisfied.
- `/uf.finale` reads `originating_issue: 298` from
  `.openspec.yaml` and threads `Closes #298` into the PR body.
