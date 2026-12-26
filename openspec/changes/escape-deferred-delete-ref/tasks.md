# Tasks

## 1. Harden deferred delete path

- [ ] 1.1 Escape `dropBranch` at the interpolation boundary in
  `internal/releases/run.go:278`: preserve literal
  `ship/release/` prefix and apply `net/url.PathEscape` to the
  tag suffix (fallback `url.PathEscape(branch)` when prefix does
  not match), import `net/url` if needed, and verify
  `go vet ./internal/releases` and `make build` pass
- [ ] 1.2 Verify `gh api` handling of `%2F` for
  `git/refs/heads`: run a manual probe with a temp branch
  containing an encoded slash or inspect existing escaped
  paths (`url.PathEscape` in `plan.go`/`run.go`) to confirm
  `gh api` does not double-encode `%2F`; record finding in a
  comment above `dropBranch` and verify no code change needed
  beyond 1.1
- [ ] 1.3 Checkpoint: `go test -race ./internal/releases` and
  `go vet ./internal/releases` pass before phase 2

## 2. Test coverage and expectations

- [ ] 2.1 Update pinned DELETE path expectations in
  `internal/releases/walk_test.go` (`deleteRef` constant) and
  `internal/releases/cut_test.go` (`"DELETE repos/acme/tool/`
  `git/refs/heads/" + branch`) to match escaped form; for
  valid semver tags `v1.10.0` the expected literal is
  unchanged (`PathEscape` leaves it intact) so the change is
  documentary, verify
  `go test -run TestCut_OlderCommitFromAReleaseBranch` and
  `TestCut_ReleaseBranchCleanup` pass
- [ ] 2.2 Add adversarial coverage in `internal/releases/`
  tests: a case where `ReleaseBranch` would be
  `ship/release/v1.0.0/../../other` (or test helper that calls
  `dropBranch` directly with that branch) and assert the
  recorded `DELETE` path is
  `DELETE repos/acme/tool/git/refs/heads/ship/release/`
  `v1.0.0%2F..%2F..%2Fother`; verify
  `go test -race ./internal/releases -run Adversarial` passes
  and would fail if escaping were removed (delete the
  `PathEscape` line and observe failure)
- [ ] 2.3 Update `internal/gh/client.go:ForceRef` comment to
  note it remains unescaped and is out of scope, linking to
  this change's design D4; verify no behavior change and
  `go vet ./internal/gh` passes
- [ ] 2.4 Checkpoint: `make ci` (tidy, proto-check, lint,
  `go test -race -shuffle=on ./...`, vuln) passes; if
  `proto/` changed also run `make proto-breaking`,
  `make mac-check`, `make android`

## 3. Documentation and changelog

- [ ] 3.1 Add `[Unreleased]` entry to `CHANGELOG.md` describing
  the hardening ("releases: escape ref in deferred
  `dropBranch` delete path (defense-in-depth, #850)") and
  update `README.md` if it documents the release branch
  lifecycle; verify `git diff --stat` shows only intended
  files and `make build` still passes

## Workflow follow-up

- Archive the change after `make ci` and review requirements
  are satisfied.
- Verify the archived result with `openspec status`.
