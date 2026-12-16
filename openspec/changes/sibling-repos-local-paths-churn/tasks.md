# Tasks

## 1. Predicate and Go-side filtering

- [x] 1.1 Define the sibling churn predicate
  (`siblingChurn`) and its `git diff HEAD`
  evaluation in `internal/dispatch/learnings.go`
  alongside `cacheChurn`/`dirtyLines`,
  covering purely added `local_paths` lines
  per the full DCF-FR-004 contract: evaluate
  only added/removed changed lines (hunk
  headers and context lines are metadata),
  require every changed line to be an added
  `-` list item attributable to a
  `local_paths` block (per the DCF-FR-004
  normative attribution algorithm: upward
  pre-image walk, first-mapping-key
  termination, fail closed when
  unattributable), match scalars
  against the normative grammar (plain,
  single-quoted, and double-quoted forms with
  charset, escape, and 4096-character
  bounds), tolerate CRLF, reject any removed
  line or added non-`local_paths` line, and
  fail closed (not churn) on unobtainable
  diffs, treating the
  `git diff` output as untrusted data-only
  input per DCF-FR-008 (no `eval`, no
  interpolation of diff content into shell
  commands, fixed-path fixed-argument git
  invocations), plus the
  DCF-FR-007 path-safety verification helper
  (symlink-resolving canonicalization against
  the operating root, regular-file check, every
  resolution or stat failure → not churn)
  that all restore sites invoke before
  predicate or restore and again after the
  restore (post-restore re-verification) —
  verify with
  `go test ./internal/dispatch -run TestSiblingChurn -count=1`
  covering guard-pass and guard-failure cases
- [x] 1.2 Extend `dirtyLines` to drop
  `.uf/sibling-repos.yaml` when the predicate
  holds, leaving existing `churnGrep`/
  `cacheChurn` behavior unchanged — verify
  with `go test ./internal/dispatch -run
  TestDirtyLines -count=1` (both sibling and
  Dewey churn cases)

## 2. Restore helpers and preflight

- [x] 2.1 Add `restoreSiblingScript(gitC
  string) string` next to
  `restoreCacheScript` in
  `internal/dispatch/learnings.go` that
  restores `.uf/sibling-repos.yaml` only when
  the DCF-FR-007 path-safety verification
  passes and the predicate holds — verify the
  generated shell contains the path-safety
  verification, the narrow predicate check,
  a fixed relative-path `git checkout HEAD
  --` for the sibling file (no `git clean`:
  the sibling file is tracked, and `clean`
  removes untracked files — the Dewey cache
  differs, per `restoreCacheScript`), and
  the post-restore re-verification, all
  invoked with a fixed argument list (no
  interpolation of diff content, per
  DCF-FR-008)
- [x] 2.2 Wire the sibling restore into Go
  preflight (`internal/dispatch/dispatch.go`
  `preflight`) before the `dirtyLines` check,
  alongside the existing Dewey cache restore
  — verify `preflight` no longer refuses a
  checkout whose only dirty file is sibling
  churn, and still refuses real sibling edits
  and path-safety guard failures (a symlinked
  or unresolvable sibling file is never
  restored and stays counted as work), and
  emits the DCF-FR-006 provenance log line
  for the restore and for every failed or
  never-run restore (path, failed step,
  reason)

## 3. Shell scripts: inspection and overlay sweep

- [x] 3.1 Extend `inspectScript` in
  `internal/dispatch/finish.go` to restore
  sibling churn before the
  `git status --porcelain | churnGrep` count,
  so the after-run inspection does not mark
  `left-work` for churn alone — verify
  `inspectScript` output contains the
  DCF-FR-007 path-safety verification, the
  sibling restore step with its DCF-FR-006
  provenance log line for success and
  failure alike (failed step, reason), the
  post-restore re-verification, and invokes
  git with a
  fixed relative path and fixed argument list
  (no diff-content interpolation, DCF-FR-008),
  and `parseInspect` no
  longer lists churn as `dirty`
- [x] 3.2 Extend `overlaySyncScript` in
  `internal/dispatch/finish.go` to restore
  sibling churn next to the `restoreCacheScript`
  call before the uncommitted check — verify
  `overlaySyncScript` output runs the
  DCF-FR-007 path-safety verification and
  post-restore re-verification, restores
  the sibling file through a fixed
  relative-path, fixed-argument git
  invocation (no diff-content interpolation,
  DCF-FR-008), and refusal no
  longer triggers for churn-only overlays
- [x] 3.3 [P] Extend `overlaysScript` in
  `internal/dispatch/upkeep_overlays.go` to
  restore sibling churn (behind the
  DCF-FR-007 path-safety verification and
  post-restore re-verification) next
  to the `restoreCacheScript` handling,
  emitting a `did` line for the restore and
  DCF-FR-006 failure provenance —
  verify `parseOverlays` reports the sibling
  restore as a `did` entry made through a
  fixed relative-path, fixed-argument git
  invocation (no diff-content interpolation,
  DCF-FR-008), and the overlay is
  eligible for fast-forward
- [x] 3.4 [P] Extend `upkeepScript` in
  `internal/dispatch/upkeep.go` similarly for
  the checkout upkeep path — verify
  `upkeepScript` output runs the DCF-FR-007
  path-safety verification and post-restore
  re-verification and restores
  sibling churn before the `dirty` count

## 4. Edge cases, tests, and verification

- [x] 4.1 Add parameterized Go tests for the
  predicate: purely added `local_paths` lines
  (single and multiple, varying indentation,
  plain and quoted scalars) → churn; CRLF
  diff lines → same result as LF; removed
  `local_paths` line → not churn; added
  `name`/`url`/`role` line → not churn; added
  `-` item under a non-`local_paths` key →
  not churn; unattributable added item → not
  churn; unobtainable `git diff` → not churn
  (fail closed); mixed diff → not churn; no
  diff → not churn — verify
  `go test ./internal/dispatch -count=1` passes
- [x] 4.2 Add integration coverage for shell
  paths: preflight with churn-only file
  passes, preflight with real edit refuses;
  overlay sweep with churn-only overlay
  fast-forwards, with real edit stays `left`;
  a symlinked sibling file is never restored
  (path-safety guard, DCF-FR-007),
  substitution between verification and
  restore is caught by post-restore
  re-verification, and diff content is
  never interpolated into shell
  commands at any restore site (untrusted-data
  rule, DCF-FR-008) — verify via shell-script
  unit tests or recorded `git diff` fixtures
  exercised by Go tests
- [x] 4.3 Verify constitution alignment:
  re-check proposal.md alignment (no new
  dependencies, no privilege change, narrow
  rule preserves real-edit detection) and
  confirm test coverage for the new predicate
  satisfies the Testability principle — verify
  `openspec validate --change
  sibling-repos-local-paths-churn --strict`
  passes and `go vet ./...` is clean
- [x] 4.4 Run the full relevant test suite and
  confirm no regressions to existing churn
  handling — verify
  `go test ./... -count=1` passes (or the
  project's CI-equivalent `make check`)
