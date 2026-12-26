# Proposal

## Why

`internal/releases/run.go:dropBranch` builds the delete path
as `repos/<repo>/git/refs/heads/<branch>` with no escaping.
A tag containing a slash would inject arbitrary path
segments and delete an unintended ref. Semver validation
blocks this today, so the risk is defense-in-depth.

## What Changes

- `dropBranch` (called from the `defer` in `Cut`) MUST escape
  the branch before interpolating it into the `DELETE` path,
  matching the escaping already used on the workflow-dispatch
  path.
- The fix MUST preserve the existing `ship/release/vX.Y.Z`
  behavior: a valid release branch continues to delete
  successfully when the escaped form is sent through `gh api`.
- Tests and fakes that pin the exact `DELETE` path MUST be
  updated to expect the escaped form.
- No change to tag validation, `ReleaseBranch` construction,
  or the default-branch (no release branch) path.
- Out of scope: `ForceRef` in `internal/gh/client.go` and any
  other unescaped `heads/<branch>` interpolation — noted in
  design for consistency but not changed here.

## Capabilities

### New Capabilities

- `release-cut`: lifecycle of a release cut — how the hub
  dispatches the release workflow, creates and cleans up the
  temporary `ship/release/<tag>` branch, and reports the
  result. This change adds the branch-cleanup escaping
  requirement to that capability.

### Modified Capabilities

None. `openspec/specs` has no prior `release-cut` or
`releases` capability in `main`; this change establishes the
first capability for the cut flow. Prior in-flight changes
introduced `release-planning` and `release-gate-approval`
separately and do not own the deferred-delete path.

### Removed Capabilities

None.

## Impact

- **Code**: `internal/releases/run.go:dropBranch` (the
  `DELETE repos/<repo>/git/refs/heads/<branch>` line),
  `internal/releases/walk_test.go` and
  `internal/releases/cut_test.go` (pinned `DELETE` path
  expectations), and any helper that builds the delete path.
- **API**: GitHub `DELETE /repos/{repo}/git/refs/heads/{ref}`
  — the escaped ref MUST still resolve to the same branch for
  valid `ship/release/vX.Y.Z` names when sent via `gh api`.
- **Docs**: None. `CHANGELOG.md` entry under `[Unreleased]`
  and `README.md` only if behavior description changes.
- **Downstream**: `make ci` (`go test -race -shuffle=on
  ./...`, `go vet`, etc.) MUST continue to pass; no new
  dependency.
