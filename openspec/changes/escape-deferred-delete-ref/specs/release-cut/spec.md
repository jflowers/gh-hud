# Spec Delta

## Requirement Numbering

- `release-cut-FR-001` … `release-cut-FR-010`
  are allocated by this change.
- `release-cut-FR-011` … `release-cut-FR-099`
  are reserved for future requirements.
- Sibling capabilities: none yet under `openspec/specs`;
  this delta touches no other capability.

## Purpose

The release-cut capability dispatches the release workflow
on a temporary `ship/release/<tag>` branch when the commit
to release is older than `HEAD`, then deletes that branch.
This delta hardens the cleanup so the branch name cannot be
abused as a path-injection vector through the tag.

## ADDED Requirements

### Requirement: Deferred branch deletion escapes the ref

`release-cut-FR-001`

The system MUST escape the dynamic portion of the branch
name before interpolating it into the `DELETE` path
`repos/<repo>/git/refs/heads/<branch>`, so a tag that
contains path separators or dot-segments cannot cause the
deletion of an unintended ref.

#### Scenario: A tag with a slash cannot escape the prefix

- **WHEN** `Cut` dispatches a release whose tag is
  `v1.0.0/../../other` (or would, if validation allowed)
  and later runs the deferred `dropBranch`
- **THEN** the `DELETE` request is sent to
  `repos/<repo>/git/refs/heads/ship/release/v1.0.0%2F..%2F..%2Fother`
  and not to `repos/<repo>/git/refs/heads/other`

#### Scenario: A valid semver tag is unchanged by escaping

- **WHEN** `Cut` dispatches a release with tag `v1.10.0` on a
  branch `ship/release/v1.10.0`
- **THEN** the deferred `DELETE` is sent to
  `repos/<repo>/git/refs/heads/ship/release/v1.10.0`, the
  same ref `gh` would delete without escaping

#### Scenario: Static prefix stays literal

- **WHEN** the branch is `ship/release/v1.10.0`
- **THEN** the `ship/release/` prefix is sent literally
  (slashes not encoded as `%2F`) and only the tag suffix
  is escaped

### Requirement: Unexpected branch names are still safe

`release-cut-FR-002`

When `dropBranch` is called with a branch that does not
start with `ship/release/`, the system MUST encode the
entire branch with path escaping so no caller can bypass
prefix-aware escaping by supplying a different branch name.

#### Scenario: Non-standard branch is fully escaped

- **WHEN** `dropBranch` is invoked with
  `feature/../../etc/passwd`
- **THEN** the `DELETE` path contains the fully escaped
  branch `feature%2F..%2F..%2Fetc%2Fpasswd` and no
  unescaped slash from the input reaches the URL

### Requirement: Valid release branches still delete

`release-cut-FR-003`

For every branch produced by `ReleaseBranch(tag)` with a
valid semver tag, the escaped `DELETE` MUST still delete
the branch when sent through `gh api` to GitHub.

#### Scenario: Typical release branch deletes

- **WHEN** a release of `v1.10.0` is cut from an older
  commit `abc123` as `ship/release/v1.10.0`
- **THEN** after dispatch the system deletes
  `ship/release/v1.10.0` successfully, `CleanupErr` is
  empty, and the test fake records
  `DELETE repos/<repo>/git/refs/heads/ship/release/v1.10.0`

#### Scenario: Max-length branch deletes

- **WHEN** a tag produces a 255-byte `ship/release/<tag>`
  branch (the GitHub limit)
- **THEN** that branch is still deleted after escaping,
  because the escaping of the tag suffix does not change
  its length for semver characters

## MODIFIED Requirements

None. No existing `release-cut` requirements in `main` to
modify.

## REMOVED Requirements

None.

## RENAMED Requirements

None.
