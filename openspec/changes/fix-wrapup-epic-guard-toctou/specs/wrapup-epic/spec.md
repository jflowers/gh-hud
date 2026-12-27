# Spec Delta

## Requirement Numbering

- `wrapup-epic-FR-001` …
  `wrapup-epic-FR-008` are allocated by this
  change.
- `wrapup-epic-FR-009` …
  `wrapup-epic-FR-015` are reserved for future
  requirements of this capability.
- Sibling capabilities: at the base commit, `openspec/specs/`
  holds no archived capabilities (only `.gitkeep`);
  concurrent in-flight changes may add some as they merge.
  This delta establishes the `wrapup-epic` capability,
  allocates `FR-001` … `FR-008` without depending on any
  sibling, and touches no sibling.

## Purpose

A wrap-up epic finishes open issues before a release is cut:
one open epic per repo, opened once by the owner through the
hub, observable to clients while it is being opened, safe to
retry after transient GitHub failures, and built only from
validated inputs.

Out of scope: restart-persistent in-flight state (the
in-flight marker is in-memory; a restart drops it together
with the in-flight RPC, and retry safety after a restart comes
from issue detection, not persisted state); automatic retries
(the owner retries; this change only makes the retry safe);
and any change to wrap-up epic shape, titles, or labels.

## ADDED Requirements

### Requirement: One open wrap-up epic per repo

`wrapup-epic-FR-001`

The system MUST allow at most one open wrap-up epic per
repository at a time, and MUST refuse any additional open for
that repo while one is open.

#### Scenario: Open epic holds the repo

- **GIVEN** a wrap-up epic for `acme/tool` `v1.3.0` is open
  (enrolled, any non-closed epic state,
  `Release.Repo == acme/tool`)
- **WHEN** a second `WrapUpRelease` for `acme/tool` is called
- **THEN** it is refused with an error wrapping `ErrWrapUp`
  whose text names `acme/tool` and `already has an open
  wrap-up epic`, and it makes no GitHub write

#### Scenario: Closed epic does not hold the repo

- **GIVEN** the only wrap-up epic for `acme/tool` is closed
- **WHEN** `WrapUpRelease` for `acme/tool` is called
- **THEN** it proceeds and opens a new epic, returning that
  epic's ref `acme/tool#<n>`

#### Scenario: Different repos are independent

- **GIVEN** `acme/tool` has an open wrap-up epic
- **WHEN** `WrapUpRelease` for `acme/other` is called
- **THEN** it proceeds and opens `acme/other`'s epic;
  `acme/tool`'s open epic does not affect it

### Requirement: In-flight guard across GitHub I/O

`wrapup-epic-FR-002`

While a `WrapUpRelease` for a repo is performing its GitHub
I/O (reading wrap-up issues, posting the release piece and
epic, wiring sub-issues), the dispatcher MUST hold an
in-flight marker for that repo, set under `d.mu` before any
network I/O, so a second concurrent call for the same repo is
refused without starting new GitHub writes. A concurrent call
for a different repo MUST proceed.

Atomicity with FR-001: the enrolled-epic check (FR-001), the
in-flight check, and the marker assignment MUST happen as one
atomic step inside a single `d.mu` critical section that
completes before any network I/O — never as separate locked
regions, which would reintroduce the check-then-act gap this
change removes. The deferred clear is registered immediately
after that atomic step, so it runs on every exit path, panic
unwinding included; a process crash loses the in-memory
marker together with the in-flight call, and the restart is
reconciled by FR-003's detection.

Marker lifecycle — the terminal-failure taxonomy:

- The marker MUST be cleared when the call returns, on every
  path: failures that made no GitHub write (owner refusal,
  case or input validation, read failures), terminal failures
  where a write persisted or its outcome is unknown (the piece
  was created and a later step failed; the `wrapUpTimeout`
  deadline fired with a POST in flight), and success once the
  epic is enrolled — after which FR-001's one-open guard holds
  the repo.
- The marker is a concurrency guard only. Retry safety after
  a return is carried by FR-003's detection, never by holding
  the marker past the call: a returned failure MUST NOT leave
  the repo permanently un-wrappable.

Timeout classification: hitting `wrapUpTimeout` (2 minutes) is
a terminal failure. The error MUST fail closed, reporting what
the attempt completed and — per FR-003 — naming the piece ref
when the piece was created; the marker clears on that return
and the retry's detection reconciles any side-effect.

#### Scenario: Overlapping owner calls for the same repo

- **GIVEN** a `WrapUpRelease` for `acme/tool` is mid-I/O
  (blocked in its `ghREST` read or a POST)
- **WHEN** a second `WrapUpRelease` for `acme/tool` is called
- **THEN** the second call is refused with an error wrapping
  `ErrWrapUp` whose text names `acme/tool` and `is being
  opened`, and it makes no GitHub write of its own

#### Scenario: Concurrent calls for different repos

- **GIVEN** a `WrapUpRelease` for `acme/tool` is mid-I/O
- **WHEN** a `WrapUpRelease` for `acme/other` is called
- **THEN** it proceeds; `acme/tool`'s in-flight marker does
  not refuse it

#### Scenario: Two concurrent calls with no open epic

- **GIVEN** no wrap-up epic for `acme/tool` is open, enrolled,
  or in flight
- **WHEN** two `WrapUpRelease` calls for `acme/tool` race
- **THEN** exactly one passes the combined critical section
  and proceeds to I/O while the other is refused with `is
  being opened` — the calls never both observe an empty
  `d.epics` and an unset marker

#### Scenario: Read failure clears the marker for the retry

- **GIVEN** a `WrapUpRelease` for `acme/tool` failed while
  reading wrap-up issues, before any POST, and has returned
- **WHEN** a second `WrapUpRelease` for `acme/tool` is called
- **THEN** it is not refused for an in-flight marker — the
  first call cleared it on return — and FR-003's detection
  governs what it posts

#### Scenario: Guard holds for the full 2-minute window

- **GIVEN** a `WrapUpRelease` for `acme/tool` whose I/O runs
  up to `wrapUpTimeout` (2 minutes)
- **WHEN** a second `WrapUpRelease` for `acme/tool` is called
  while the first is still executing
- **THEN** the second call is refused with `is being opened`
  for the full duration; the marker is never cleared before
  the first call returns

### Requirement: Retry safety after partial GitHub failure

`wrapup-epic-FR-003`

A `WrapUpRelease` MUST NOT create a duplicate of an issue it
or an earlier attempt already created. The wrap-up epic opens
two issues with deterministic titles — the release piece
`Cut release <tag> of <repo>` and the epic
`Release <repo> <tag>` — and the system commits to detection
as the single retry-safety mechanism:

- Before posting an issue with a deterministic title, the
  system MUST look for an existing open issue with that title
  authored by the authenticated owner (the account gh-hud
  acts as) in the same repository, and when it finds one, MUST
  reuse it instead of posting. Provenance is part of the
  match: a same-titled issue from any other author MUST NOT
  be reused or enrolled — GitHub allows duplicate titles, so
  title alone is not an authenticator.
- The match is exact and case-sensitive on the title,
  restricted to open issues, and considers every open issue
  in the repository — paginating through at most 10 pages of
  100 (GitHub's per-page maximum) and failing closed with an
  error naming that cap beyond 1000 open issues. Multiple
  owner-authored open matches MUST fail closed with
  an error naming the refs, rather than guessing which to
  reuse.
- The authenticated owner is the login of the credential the
  `rest` seam authenticates as, resolved fresh at the start
  of each wrap-up attempt — never cached across restarts —
  and an unresolvable identity fails closed. The provenance
  comparison is the issue's author login against that
  resolved login.
- When the lookup itself fails, the attempt MUST fail closed —
  refuse to post — rather than post over an unknown state.
- Detection is a stateless repository lookup, so it reconciles
  retries in-process and after a hub restart alike.

When a failure leaves an orphan — the piece POST succeeded and
a later step failed — the returned error MUST name the piece
ref (e.g. `acme/tool#201`) so the owner can see what to clean
up. The next attempt reuses an open owner-authored orphan or,
once the owner has closed it, posts a fresh piece; gh-hud
never has two of its own open issues with the same
deterministic title.

Wiring mutations follow the same discipline: the piece's
comment is posted only on the fresh-creation path (a reused
piece skips it), label application is idempotent (applying a
label the issue already carries is a no-op), in-memory
enrollment is idempotent, and a wiring failure's error MUST
name what completed so the retry reconciles from that point.

#### Scenario: Piece created, epic failed, retry reuses the
piece

- **GIVEN** an attempt for `acme/tool` `v1.3.0` posted the
  piece `Cut release v1.3.0 of acme/tool` authored by the
  owner, then failed opening the epic and returned an error
  naming the piece ref
- **WHEN** `WrapUpRelease` for `acme/tool` is retried
- **THEN** the retry's detection finds the owner-authored open
  piece and reuses it, `acme/tool` still has exactly one
  owner-authored open issue titled
  `Cut release v1.3.0 of acme/tool`, and the retry proceeds to
  open and enroll the epic

#### Scenario: Orphan closed by hand, retry proceeds fresh

- **GIVEN** a prior attempt orphaned the piece and the owner
  closed it on GitHub
- **WHEN** `WrapUpRelease` for `acme/tool` is retried
- **THEN** detection finds no owner-authored open issue
  titled `Cut release v1.3.0 of acme/tool`, the retry posts a
  fresh piece, and exactly one such owner-authored open issue
  exists afterwards

#### Scenario: Epic already open from a failed enroll, retry
reuses it

- **GIVEN** a prior attempt created the piece and the epic but
  failed before enrolling, so `d.epics` shows nothing for
  `acme/tool`
- **WHEN** `WrapUpRelease` for `acme/tool` is retried
- **THEN** detection reuses both open issues, no second issue
  titled `Release acme/tool v1.3.0` is posted, and the retry
  enrolls the existing epic

#### Scenario: Detection failure fails closed

- **GIVEN** a retry whose piece-title lookup fails with a
  network error
- **WHEN** the lookup fails
- **THEN** the attempt is refused with the lookup error and
  makes no piece POST; it never posts blind over an unknown
  state

#### Scenario: An alien same-titled issue is not reused

- **GIVEN** an open issue titled
  `Cut release v1.3.0 of acme/tool` authored by someone other
  than the owner
- **WHEN** `WrapUpRelease` for `acme/tool` runs
- **THEN** detection does not reuse or enroll the alien issue,
  the attempt posts its own piece, and later detection still
  tells them apart by author

#### Scenario: Two owner-authored matches fail closed

- **GIVEN** two open issues titled
  `Cut release v1.3.0 of acme/tool`, both authored by the
  owner (a corrupted state)
- **WHEN** `WrapUpRelease` for `acme/tool` runs its detection
  step
- **THEN** the attempt is refused with an error naming both
  refs, and no piece POST is made

#### Scenario: Restart is reconciled by detection

- **GIVEN** a hub restart lost the in-memory marker while an
  orphaned piece `Cut release v1.3.0 of acme/tool` stayed open
  on GitHub
- **WHEN** `WrapUpRelease` for `acme/tool` is attempted on the
  restarted hub
- **THEN** detection finds and reuses the open piece and no
  duplicate is posted

### Requirement: Hub per-repo mutual exclusion

`wrapup-epic-FR-004`

The hub MUST enforce the same one-in-flight-per-repo
discipline as the dispatcher: `Hub.WrapUpRelease` MUST hold
its own per-repo marker (`Hub.wrappingUp`, guarded by the
hub's `h.wrapMu`) for the duration of the RPC, setting it
before it calls the dispatcher and clearing it when the RPC
returns — its deferred clear is registered when the marker is
set, so it too runs on every exit path, panic unwinding
included, and a process crash drops it with the call.
Overlapping RPCs for the same repo MUST be refused at
the hub, making zero dispatcher calls; RPCs for different
repos MUST proceed concurrently. The dispatcher's own guard
(FR-002) remains a separate, independently-pinned invariant —
defense in depth, not a substitute for the hub guard.

#### Scenario: Two hub RPCs for the same repo

- **GIVEN** a `Hub.WrapUpRelease` RPC for `acme/tool` is in
  flight, blocked in the dispatcher's I/O
- **WHEN** a second `Hub.WrapUpRelease` RPC for `acme/tool`
  arrives at the hub
- **THEN** the hub refuses it with an error wrapping `ErrWrapUp`
  whose text names `acme/tool` and `is being opened`, the
  dispatcher's `WrapUpRelease` is called exactly once in
  total, and exactly one GitHub epic-opening sequence runs

#### Scenario: Different repos at the hub

- **GIVEN** a `Hub.WrapUpRelease` RPC for `acme/tool` is in
  flight
- **WHEN** a `Hub.WrapUpRelease` RPC for `acme/other` arrives
- **THEN** the hub forwards it and both RPCs proceed
  concurrently

#### Scenario: Hub marker clears on return

- **GIVEN** the `Hub.WrapUpRelease` RPC for `acme/tool` has
  returned (success or terminal failure)
- **WHEN** a new `Hub.WrapUpRelease` RPC for `acme/tool`
  arrives
- **THEN** it is not refused for the hub marker — the prior
  RPC cleared it on return — and FR-002/FR-003 govern it

### Requirement: In-flight wrap-up visible to clients

`wrapup-epic-FR-005`

While a wrap-up epic for a repo is being opened, the hub's
snapshot MUST expose that in-flight state so clients can
disable the Wrap Up affordance for that repo during the RPC.
The interface contract is fixed: the hub snapshot carries
`WrappingUp []string` (repo names), projected to the proto
Snapshot field `wrapping_up_repos` (`repeated string`,
additive — an older hub never sends it, an older client
ignores it). The field follows the repo's four-part
additive-field rule: the proto field, a line in
`internal/api/convert.go`, a non-zero value in a round-trip
test, and `make proto`. `README.md` MUST be updated to
describe the disabled Wrap Up affordance in the same PR.

#### Scenario: Mac button reflects in-flight state

- **GIVEN** a `Hub.WrapUpRelease` RPC for `acme/tool` is in
  flight
- **WHEN** the hub publishes a snapshot
- **THEN** the snapshot's `WrappingUp` list contains
  `acme/tool`, the API projection carries `wrapping_up_repos`
  with `acme/tool`, and a client reading it can determine the
  Wrap Up action for `acme/tool` is unavailable

#### Scenario: In-flight state clears after completion

- **GIVEN** the `WrapUpRelease` RPC for `acme/tool` has
  returned (success or terminal failure) and the hub has
  published its next snapshot
- **THEN** `acme/tool` is absent from `WrappingUp` and from
  `wrapping_up_repos`

#### Scenario: The new field round-trips

- **GIVEN** a snapshot whose `WrappingUp` is `["acme/tool"]`
- **WHEN** it is encoded to the proto form and decoded back
- **THEN** the decoded snapshot carries `wrapping_up_repos`
  `["acme/tool"]` — the non-zero value survives the round trip

#### Scenario: Backward compatibility

- **GIVEN** an older client that does not know
  `wrapping_up_repos`
- **WHEN** it reads a snapshot carrying a non-empty list
- **THEN** it still decodes and works — it just does not
  disable the button early, and the hub-side refusal remains
  the safety net

### Requirement: Owner-only, agent-refused

`wrapup-epic-FR-006`

Only the owner (hub-authenticated `CallerOwner` and direct
`Dispatcher.owns` holder) MUST be able to open a wrap-up epic;
the agent token MUST be refused. Non-GitHub failures (bad case
id, no such case, no wrap-up answer, a pull request or closed
issue in the wrap-up list) MUST be reported with `ErrWrapUp`
(or `ErrBadCaseID` for the id) and MUST NOT create GitHub
state.

#### Scenario: Follower cannot open wrap-up

- **GIVEN** a dispatcher without `owns`
- **WHEN** it calls `WrapUpRelease` with a valid case id
- **THEN** the call is refused with the follower error and no
  GitHub request is made

#### Scenario: Wrap-up names only open issues

- **GIVEN** a wrap-up answer naming issue `acme/tool#7` that
  is a pull request, or is closed
- **WHEN** `WrapUpRelease` runs
- **THEN** it fails with an error wrapping `ErrWrapUp` that
  names `acme/tool#7`, and no GitHub POST is made

### Requirement: Conventional test discipline

`wrapup-epic-FR-007`

Tests for these requirements MUST synchronize via channels (or
the dispatcher's own lock), not via sleep, poll, or short
deadline. Each requirement MUST have at least one test that
fails when the covering code is deleted, asserting the exact
ref, error, and mutation log. Tests MUST run with `-race` and
MUST NOT read the developer's own git config, `gh` login, or
state directory.

#### Scenario: Guard is pinned without timing

- **GIVEN** the channel-synchronized concurrent-call test for
  the in-flight guard
- **WHEN** the marker assignment is removed from the
  dispatcher's critical section
- **THEN** that test fails — without any sleep, poll, or
  deadline deciding the outcome

#### Scenario: Detection is pinned

- **GIVEN** the partial-failure retry test (piece POST
  succeeds, epic POST fails, retry runs)
- **WHEN** the detection lookup is removed so the retry would
  post a second piece
- **THEN** that test fails on the duplicate-title assertion

### Requirement: Inputs validated before GitHub I/O

`wrapup-epic-FR-008`

Before any GitHub API path, issue title, or issue body is
built from them, the system MUST validate the inputs a
wrap-up depends on — rejecting rather than normalizing them:

- the case id through the existing case-id check;
- the repo as exactly `owner/name`: one `/` separating two
  parts, each 1–100 characters drawn from ASCII letters,
  digits, hyphen, underscore, and dot, and starting and ending
  with an alphanumeric character (so `..`, any dot- or
  hyphen-led part, whitespace, control characters, `%`, and an
  embedded `/` are all refused);
- the tag as a version accepted by
  `golang.org/x/mod/semver.IsValid` (a leading `v`, a valid
  core, optional prerelease/build metadata) with a total
  length of at most 64 characters — semver build metadata is
  otherwise unbounded, and an oversized tag is rejected
  before it reaches a title or body.

Validation failures MUST return `ErrWrapUp` (or `ErrBadCaseID`
for the id) naming the invalid value, and MUST make no GitHub
request.

#### Scenario: Malformed repo is refused before any request

- **GIVEN** a release_due case whose `Repo` is `../../etc`,
  `acme/`, `a b/c`, or contains control characters
- **WHEN** `WrapUpRelease` is called for it
- **THEN** it is refused with an error wrapping `ErrWrapUp`
  naming the invalid repo, and no GitHub request is made

#### Scenario: Malformed tag is refused before any request

- **GIVEN** a release_due case whose wrap-up action carries a
  tag that is not a valid `v`-prefixed semantic version (e.g.
  `1.3.0; rm -rf /`) or is valid semver but longer than 64
  characters
- **WHEN** `WrapUpRelease` is called for it
- **THEN** it is refused with an error wrapping `ErrWrapUp`
  naming the invalid tag, and no GitHub request is made

#### Scenario: Values are rejected, never normalized

- **GIVEN** a release_due case whose `Repo` is ` acme/tool `
  with surrounding whitespace
- **WHEN** `WrapUpRelease` is called for it
- **THEN** it is refused with an error wrapping `ErrWrapUp`
  naming the value exactly as received — no trimming happens
  — and no GitHub request is made

## MODIFIED Requirements

None. This is the first delta for this capability.

## REMOVED Requirements

None.
