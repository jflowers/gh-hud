# Design

## Context

See `proposal.md` for motivation. Current state:

- `ReleaseBranch(tag)` (`internal/releases/run.go:78`) returns
  `ship/release/` + tag and enforces the 255-byte GitHub ref
  limit.
- `Cut` (`run.go:182`) dispatches the release workflow on that
  branch when `p.SHA != p.Head`, then defers
  `dropBranch(ctx, api, repo, branch)` to clean it up.
- `dropBranch` (`run.go:275`) calls
  `api.Delete(ctx, "repos/"+repo+"/git/refs/heads/"+branch)`
  with no escaping. `api.Delete` is `gh.Client.Delete`, which
  runs `gh api -X DELETE <path>` without further encoding.
- Semver validation (`internal/releases/plan.go:semverTag`) blocks
  slashes in `tag` today, so the concatenation cannot be
  exploited at present. The PR #771 review (LOW, adversary)
  asks for escaping as hardening in case that validation ever
  relaxes.
- Other release paths already escape the dynamic segment with
  `url.PathEscape` before interpolating into a REST path
  (`releases.go`, `plan.go`, `run.go` for workflow names and
  commit refs). The deferred delete is the outlier.
- `internal/gh/client.go:ForceRef` patches
  `repos/%s/git/refs/heads/%s` unescaped as well — noted for
  consistency but out of scope for this issue (see Non-Goals).

## Goals / Non-Goals

**Goals:**

- Harden the deferred `DELETE` so a tag containing a path
  separator, dot-segment, or encoded character cannot cause an
  unintended ref deletion, even if semver validation is later
  relaxed or bypassed.
- Preserve existing behavior for every valid `ship/release/vX.Y.Z`
  branch: the `DELETE` succeeds with the same observable effect
  when sent through `gh api`.
- Keep the change minimal — one interpolation site plus its
  test expectations — so review cost is low and backport risk
  is minimal.

**Non-Goals:**

- Hardening `ForceRef` or any other `heads/<branch>`
  interpolation. That is a separate consistency pass.
- Changing tag validation, `ReleaseBranch` construction, the
  `ship/release/` prefix, or the default-branch (no branch)
  dispatch path.
- Adding new configuration, flags, or API surface.
- Changing branch-deletion error handling or retry.

## Decisions

### D1 — Escape the dynamic tag, not the whole branch

**Decision:** `dropBranch` MUST preserve the static prefix
`ship/release/` literally and apply `url.PathEscape` to the
tag-derived suffix only, rather than encoding the whole
branch with `url.PathEscape(branch)`.

Formally:

```
escaped := "ship/release/" + url.PathEscape(
  strings.TrimPrefix(branch, "ship/release/"))
if !strings.HasPrefix(branch, "ship/release/") {
  escaped = url.PathEscape(branch)
}
```

or equivalently, let `Cut` pass `tag` alongside `branch` and
compute `ship/release/` + escaped tag in `dropBranch`.

**Why:** For every valid tag `v1.10.0` escapes to itself, so
the URL stays `.../heads/ship/release/v1.10.0` — no behavior
change, no risk of breaking the delete. Encoding the whole
branch would produce `ship%2Frelease%2Fv1.10.0`, whose
treatment depends on whether GitHub and `gh api` decode
`%2F` before routing the ref. GitHub's `git/refs` API
documents refs like `heads/feature/foo` with literal
slashes; `%2F` preservation is server-dependent (some
proxies reject encoded slashes, some decode them). Keeping
the prefix literal avoids betting on that behavior.

**Alternatives considered:**

- `url.PathEscape(branch)` on the whole branch — rejected:
  changes every current valid URL, requires proving `%2F`
  round-trips through `gh` and GitHub identically; no
  evidence in this repo.
- `url.QueryEscape` — rejected: encodes spaces as `+`, wrong
  for a path segment.
- Validate-and-reject instead of escape — rejected: a
  validation-only fix would re-introduce risk if a caller
  later adds a tag source that bypasses the check; escaping
  is the last line before the wire and composes with
  validation.

### D2 — Keep escaping in `dropBranch`, the last mile

**Decision:** The fix lives in `dropBranch` (or a small helper
it calls), not in `Cut` or `ReleaseBranch`. Validation and
construction stay where they are; escaping is applied at the
interpolation boundary.

**Why:** Escaping at the interpolation site follows the
existing pattern in `releases` (each REST path escapes its
dynamic segment just before concatenation) and guarantees
that any future caller of `dropBranch` inherits the
hardening. Moving it earlier would scatter responsibility.

**Alternative:** Escape in `ReleaseBranch` — rejected:
`ReleaseBranch` is a pure `ship/release/` + tag constructor
used for both creation (`pushBranch` body `ref` field, not a
path) and deletion; its return value is also stored in
`CutResult.Ref` and displayed to users. Encoding there would
leak transport concerns into display and creation paths.

### D3 — Update pinned test expectations

**Decision:** `internal/releases/walk_test.go` and
`internal/releases/cut_test.go` expectations that pin the
exact `DELETE` path MUST be updated to the escaped form.
Because valid tags are unchanged by escaping, the expected
path for `ship/release/v1.10.0` stays the same
(`url.PathEscape("v1.10.0") == "v1.10.0"`), so the primary
update is documentary: add a case where the tag contains
characters requiring escaping (e.g., `v1.0.0/../../other`)
and assert the `DELETE` path encodes them.

**Why:** Existing tests would pass with tag-only escaping
without change (valid tag has no escapable chars), but the
change should still be covered by a test that would fail if
escaping were removed. Adding an adversarial tag case proves
the requirement.

### D4 — Out-of-scope `ForceRef` noted, not changed

**Decision:** `ForceRef` in `internal/gh/client.go` also
interpolates `branch` unescaped. It is out of scope for
this change; `design.md` records it for a follow-up.

**Why:** The issue explicitly limits scope to the deferred
`Delete` in `dropBranch`. Bundling `ForceRef` would widen the
blast radius and risk conflating review of two code paths
with different semantics (one patches a ref to a SHA, one
deletes it).

## Risks / Trade-offs

- [GitHub rejects `%2F` in the ref path] → A tag that was
  previously rejected by semver validation could now be
  escaped to a path GitHub refuses, surfacing as a
  `couldn't delete ...; delete it by hand` message. This is
  acceptable: such a tag is already outside the contract, and
  manual cleanup is the existing failure mode.

- [Caller bypasses `ReleaseBranch` and passes a raw branch
  with extra slashes] → The prefix-aware fallback
  `url.PathEscape(branch)` still encodes every slash when the
  prefix does not match, preventing traversal. That encoding
  may produce a non-routable ref, which again degrades to
  manual cleanup.

- [Double-encoding by `gh api`] → `gh api` does not re-encode
  an already-encoded `%2F` in tests for this repo (observe
  `url.PathEscape` use elsewhere passing through `gh api`
  without double-encoding). If it did, the delete would fail
  with `404` and surface as `CleanupErr`, the same degradation.
  The implementation MUST verify this with a live `gh api`
  probe or by inspecting the existing escaped paths in
  `releases` tests.

- [Change to test seams leaks] → Risk low: `fakeGitHub`
  records `method + " " + path` verbatim, so any escaping bug
  is caught by the `deleteRef` expectation.

## Migration Plan

1. Update `dropBranch` to escape as in D1.
2. Update `walk_test.go`/`cut_test.go` to expect escaped paths
   and add adversarial tag case.
3. Run `go test -race ./internal/releases` and `make ci`.
4. Deploy: no migration step — the next `Cut` that creates a
   `ship/release/<tag>` branch will delete with the escaped
   path; a branch left by a prior unescaped path is already
   gone or is a literal ref that manual deletion handles.

Rollback: revert the single `dropBranch` line and its test
expectations; no data migration.

## Open Questions

None that block specs or tasks. The `%2F` handling of
`gh api` and GitHub's `git/refs` is flagged as a verification
step in tasks, not an open design question.
