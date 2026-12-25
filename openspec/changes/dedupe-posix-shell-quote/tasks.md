# Tasks

## 1. Shared stdlib-only escaper package

- [x] 1.1 Create `internal/shellquote/quote.go`
  with `Quote` and `QuoteTilde` as the verbatim
  `'\''` logic plus GoDoc citing POSIX and the
  deduplication, importing only `strings`; verify
  with `go vet ./internal/shellquote` and
  `go list -f '{{.Deps}}' ./internal/shellquote`
  shows only stdlib.
- [x] 1.2 Add `internal/shellquote/quote_test.go`
  with table for `Quote` (`plain`, `a b`, `a'b`,
  `EVIL') ;; *) echo pwned`, the empty string,
  `two\nlines`) and injection check via
  `bash -c printf` that skips (not fails) when
  bash is absent (`exec.LookPath`) or
  `testing.Short()` is set, plus table for
  `QuoteTilde` (`~`, `~/a b`, `~/it's`,
  `/abs`, `~user/x`); verify
  `go test -race ./internal/shellquote` passes.
- [x] 1.3 Run checkpoint: `go test -race -shuffle=on
  ./internal/shellquote` green before next phase.

## 2. Migrate duplicates to the shared source

- [x] 2.1 Rewire `internal/lean/remote.go` so
  `Quote` delegates to `shellquote.Quote`; verify
  `go test -run TestQuote ./internal/lean` still
  passes.
- [x] 2.2 Rewire `internal/dispatch/machine.go`
  so `shellQuote` delegates to `shellquote.Quote`
  and `shellQuoteTilde` to
  `shellquote.QuoteTilde`; keep local wrapper names;
  verify `go test -run TestShellQuote
  ./internal/dispatch` and full dispatch call-site
  suites (`finish_test.go`, `procgroup_test.go`,
  `deweyreindex_test.go`) pass.
- [x] 2.3 Remove `shellQuote` from
  `internal/slacknotify/slacknotify.go` and import
  `shellquote`; update `call` to use
  `shellquote.Quote`; verify
  `go test -run TestStatusOverSSH|TestNudgeOnHub
  ./internal/slacknotify` passes.
- [x] 2.4 Rewire `cmd/gh-hud/toolkit_hub.go`'s
  `shellWord` escape arm to delegate to
  `shellquote.Quote`, keeping the quote-if-needed
  guard (a fourth verbatim copy the design
  inventory missed, found by the proof below);
  verify `go build ./...` and `go vet ./cmd/...`
  pass.
- [x] 2.5 Verify deduplication proof: `grep -rn
  "ReplaceAll.*'\\\\''" --include="*.go"
  internal/` returns only
  `internal/shellquote/quote.go`, and a repo-wide
  sweep over tracked non-test Go files finds no
  other `'\''` reimplementation; fail the task if
  any other hit remains.
- [x] 2.6 Run checkpoint: `go test -race -shuffle=on
  ./internal/lean ./internal/dispatch
  ./internal/slacknotify` and `go vet ./...` pass.

## 3. Close the uncovered '\'' branch

- [ ] 3.1 Add a `'`-containing case to
  `internal/slacknotify/slacknotify_test.go`
  (for example ref containing `it's` or command
  containing `'`) that asserts the built shell line
  contains `'it'\''s'` through the fake Runner;
  verify the new test fails if the shared call is
  reverted to a naive quote.
- [ ] 3.2 Confirm lean and dispatch wrapper tables
  still assert exact quoted output for `it's` and
  hostile inputs, proving every call site remains
  covered; verify with `go test -race ./...` that
  no test suite lost its `'` path coverage.
- [ ] 3.3 Run checkpoint: `go test -race -shuffle=on
  -cover ./internal/shellquote ./internal/lean
  ./internal/dispatch ./internal/slacknotify` shows
  the `'\''` branch covered in all three consumers.

## 4. Verification and polish

- [ ] 4.1 Run the full suite as CI does:
  `make ci` (tidy, proto-check, lint, `go test
  -race -shuffle=on ./...`, vuln); verify no
  formatting drift (`gofmt -l` and `goimports -l`
  list nothing) and coverage floor holds.
- [ ] 4.2 Add `internal/shellquote` to the
  Where-things-live table in `AGENTS.md` (the
  canonical structure doc, made non-optional per
  spec review); `README.md` needs no behavior
  section because the change is not user-visible.
- [ ] 4.3 Add `[Unreleased]` entry to `CHANGELOG.md`
  describing the refactor with no behavior change
  and link to issue #755.

## Workflow follow-up

- Archive the change (`/opsx-archive`) once review
  requirements are satisfied.
- `/uf.finale` reads `originating_issue: 755` from
  `.openspec.yaml` and threads `Closes #755` into
  the PR body.
