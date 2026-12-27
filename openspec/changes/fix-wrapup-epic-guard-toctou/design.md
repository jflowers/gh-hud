# Design

## Context

`WrapUpRelease` (`internal/dispatch/
release_wrapup.go:83`) opens two GitHub issues
(the human-gate release piece and the tracking
epic) plus up to 10 wiring mutations, all inside a
2-minute `wrapUpTimeout`. Commit 6972c40 added
`Dispatcher.wrappingUp map[string]bool` (guarded
by `d.mu`) so a second concurrent call for the
same repo sees `is being opened` while the first
is mid-I/O. What remains from review r4995220302:

1. **No duplicate guard on retry**: the
   `defer delete(wrappingUp[repo])` clears the
   marker on every return, which is correct for a
   concurrency guard — but nothing stops a retry
   from re-posting the piece. If the piece POST
   succeeds and the epic POST fails (orphaned
   `Cut release ...` issue on GitHub, nothing
   enrolled), a retry passes `busy=false,
   opening=false` and opens a duplicate piece in
   the owner's name. The gap is the missing
   detection step (D2), not the clear itself
   (revised D1).
2. **No client visibility**: `wrappingUp` is
   dispatch-private. The Mac button stays
   enabled during the 2-minute RPC, so two taps
   both reach the hub; the second gets a hub
   error but the UX is a late failure, not a
   disabled affordance. Clients only talk to the
   hub, so visibility must come via snapshot/API.
3. **Hub has no per-repo guard**: `Hub.
   WrapUpRelease` (`internal/hub/release.go:119`)
   just delegates to `d.WrapUpRelease`. The
   pattern already exists at `Hub.CutRelease`
   (`h.cutting[repo]` under `h.cutMu`, set
   before `releases.Cut`, deferred clear) — the
   wrap-up path never got its equivalent.
4. **Inputs reach GitHub paths unvalidated**:
   `repo` is interpolated straight into
   `repos/<repo>/issues` paths and issue titles,
   and `tag` into titles and bodies, with no
   format check at this layer (Constitution V,
   AGENTS.md validate-before-use).

The fix direction from #630 is: an in-flight
marker set before the I/O, cleared on terminal
failure. Dewey learning
`dispatch-20261220T215014` adds: make retries
safe by detecting the partially-created state
before writing again.

## Goals / Non-Goals

### Goals

- Overlapping `WrapUpRelease` calls for the
  same repo never create two GitHub epics,
  including via retry after partial failure and
  across a hub restart.
- The 2-minute window is observable to clients
  so the Wrap Up affordance reflects hub state.
- Wrap-up inputs are validated before they reach
  a GitHub path, title, or body.
- No new dependencies, no new config.

### Non-Goals

- Changing wrap-up epic shape, titles, labels,
  or the one-open-per-repo invariant itself.
- Restart-persistent in-flight state —
  `wrappingUp` stays in-memory; a restart that
  loses it is acceptable because the restart
  also drops the in-flight RPC and D2's
  detection is stateless, so the first retry
  after a restart reconciles any orphan.
- Retrying automatically — the owner retries;
  the fix only makes that retry safe.

## Decisions

### D1 — The marker is a concurrency guard,
cleared on every return

**Decision**: keep `wrappingUp[repo]=true` set
inside the `d.mu` critical section before any
I/O, and keep the existing `defer delete` that
clears it on every return — success, pre-POST
failure, and post-piece terminal failure alike.
The critical section is one atomic step shared
with the one-open guard: the `d.epics` check, the
`wrappingUp` check, and the marker assignment
happen together under `d.mu` and complete before
any I/O, so separate locked regions cannot
reintroduce the check-then-act gap. The defer is
registered immediately after that atomic step, so
it also runs during panic unwinding; a process
crash drops the marker with the call and D2
reconciles the restart. Do not build a
conditional clear that holds the
marker after side-effecting failures. Retry
safety is carried entirely by D2's detection,
which is stateless and therefore reconciles the
same cases a held marker would (in-process retry
and post-restart retry) without a clear-seam or
DOS risk.

**Why** (revised at the spec review gate): the
first draft of this decision held the marker
after piece-created failures so a retry would be
refused — but that refusal had no in-process
clear seam (a transient network error would block
wrap-up for that repo until a hub restart), and
the restart it deferred to re-created the
duplicate anyway. Holding the marker adds a state
that detection makes redundant; #630's own fix
direction ("an in-flight marker set before the
I/O, cleared on terminal failure") reads the same
way once detection exists. Clearing on every
return keeps the guard's meaning single: "a call
is executing for this repo."

**Alternatives**: hold the marker until manual
cleanup (rejected — unbounded hold with no clear
seam; a transient failure DOSes the repo, and
restart reconciliation still needed detection);
hold `d.mu` across the I/O (rejected — blocks the
dispatcher for 2 minutes; starves
refresh/polling); make `wrappingUp` a
`sync.Mutex` per repo (rejected — same blocking
and needs try-lock plumbing); do nothing and
rely on GitHub's duplicate-title detection
(rejected — GitHub allows same-title issues).

### D2 — Detect the already-created issue before
posting again (required, both titles)

**Decision**: before each of the two
deterministic-title POSTs — the piece
`Cut release <tag> of <repo>` and the epic
`Release <repo> <tag>` — look up open issues
authored by the authenticated owner with that
exact, case-sensitive title in the target
repository and reuse the found issue instead of
posting. Provenance is part of the match: a
same-titled issue from any other author is never
reused or enrolled (GitHub allows duplicate
titles; title alone is not an authenticator), and
two owner-authored matches fail closed naming
both refs. The lookup paginates open issues through
at most 10 pages of 100 (GitHub's per-page maximum),
failing closed with an error naming that cap beyond
1000 open issues. The authenticated owner is the
login of the credential the `rest` seam authenticates
as, resolved fresh at the start of each attempt —
never cached across restarts — and an unresolvable
identity fails closed. If the lookup errors, fail closed:
return the error without posting. The lookup is
stateless (a read of open issues filtered by
title and author through the existing `rest`
seam), so the same step reconciles retries
in-process, retries after a hub restart, and the
enroll-failure orphan-epic case. Detection is
required, not optional (revised at the spec
review gate): the spec commits to detection as
the single retry-safety mechanism — no
refuse-while-held alternative remains.

**Why**: learning `dispatch-20261220T215014`
calls this the retry-safety half of the fix, and
the spec review gate found the drafted OR
(refuse while held OR detect and reuse) let an
implementer ship the weaker refusal path while
still passing. Budget: at most two extra reads
per wrap-up attempt — an owner-initiated action
that is rare next to all-day polling (AGENTS.md's
budget rule targets polling), bounded, and it
reuses the existing `rest` seam rather than
adding a query to a refresh.

**Alternatives**: refuse retries while a marker
is held (rejected — see D1; unbounded hold, and
restart still needed detection); require the
owner to delete the orphan first (rejected — poor
UX for a transient); make the POST idempotent via
a client nonce (rejected — GitHub Issues has no
such nonce).

### D3 — Hub-side per-repo guard mirroring
CutRelease

**Decision**: add `Hub.wrappingUp
map[string]bool` guarded by a new `h.wrapMu`,
mirroring the `Hub.CutRelease` precedent
(`h.cutting[repo]` under `h.cutMu`) — set before
the dispatch call inside `Hub.WrapUpRelease`,
deferred clear on return, so overlapping RPCs for
the same repo are refused at the hub with
`is being opened` and zero dispatcher calls. The
dedicated mutex (not `h.mu`) keeps the guard from
contending with snapshot publishing, matching the
cut-release pattern exactly.

**Why**: precedent is `Hub.CutRelease` at
`release.go:157`; consistency and defense in
depth. The hub is the only part that dispatches,
so its guard is the right place for per-repo
mutual exclusion visible to snapshot publishing.

**Alternatives**: guard only in dispatch
(rejected — hub still accepts overlapping RPCs
and has no snapshot signal); guard only in hub
(rejected — direct `Dispatcher.WrapUpRelease`
calls in tests and `dispatch` callers bypass the
hub; both layers guard, each pinned by its own
test).

### D4 — Expose in-flight wrap-up to clients via
snapshot/API

**Decision**: the hub snapshot carries
`WrappingUp []string` — repo names whose wrap-up
is being opened — projected to the proto Snapshot
field `wrapping_up_repos` (`repeated string`,
additive). `Hub.WrapUpRelease` manages the list
under `h.wrapMu` (same lock as D3); the hub
update that publishes the snapshot after
`WrapUpRelease` returns (success or failure)
clears the entry, so clients polling snapshots see
the affordance promptly. The field follows the
repo's four-part additive-field rule: the proto
field, a line in `internal/api/convert.go`, a
non-zero value in a round-trip test, and
`make proto`. `README.md` is updated in the same
PR — the disabled Wrap Up affordance is a
guaranteed user-facing change, not a conditional
one.

The proto change is one new repeated field on the
Snapshot message — same upgrade contract as
existing snapshots: older clients still work
(they ignore the field), older hubs just don't
send it.

**Why**: closes "the Mac button stays enabled
during a 2-min RPC." AGENTS.md's rule — clients
only talk to the hub — means the hub must carry
the signal; clients read snapshots and send
commands. A button that disables on in-flight
state turns a late RPC error into an upfront
affordance.

**Alternatives**: return a special error code and
let the client disable locally after one failure
(rejected — needs no new field but the first
double-tap still fires a duplicate RPC); do
nothing client-side and rely on hub refusal alone
(rejected — fixes double-open but not UX).

### D5 — Testing discipline

**Decision**: pin the guard with channel-
synchronized tests, never sleeps or deadline
polls (per AGENTS.md). The existing
`TestWrapUpRelease_OneAtATime` already holds a
`ghREST` hook on a channel to prove that a second
call while the first is in-flight sees
`is being opened`. Extend that shape to cover
partial-failure retry (piece POST succeeded, epic
POST failed, retry reuses the piece via
detection), detection-fails-closed, the hub guard
(exactly one dispatcher call on overlapping RPCs),
and the validation table. Each test asserts the
exact error string, the exact refs, and the exact
mutation log; deleting any guard line makes a
test fail. Subprocess-heavy paths check
`testing.Short`.

**Why**: AGENTS.md test guidance directly. Prior
learnings (`test-coverage-20261220T215016`,
`go-testing-20261220T215257`) show the failure
modes that need this shape: unwired helpers and
poll-without-assert.

### D6 — Validate wrap-up inputs by strict rejection

**Decision**: validate repo and tag before any
GitHub path, title, or body is built from them,
rejecting rather than normalizing. Repo: exactly
one `/` separating two parts, each 1–100
characters drawn from ASCII letters, digits,
hyphen, underscore, and dot, starting and ending
with an alphanumeric character — a small check
sitting beside `CheckCaseID`. Tag: a version
accepted by `golang.org/x/mod/semver.IsValid`
(already imported by this file's package; leading
`v` required, prerelease/build metadata accepted
— they are valid semver and safe in titles
verbatim). Failures return `ErrWrapUp` naming the
invalid value with zero GitHub requests.

**Why**: Constitution V and AGENTS.md require
validation before a value reaches a command,
path, or API URL, and `release_wrapup.go`
interpolates `repo` into `repos/<repo>/issues`
and `tag` into titles and bodies today — this
check is the layer's own guard, not a trust in
upstream callers. Strict rejection beats
normalization (trim, collapse) because a value
needing cleanup signals an upstream bug, and
silently trimmed input could act on a different
repo than the owner saw.

**Alternatives**: normalize-then-accept
(rejected — masks upstream bugs and can change
which repo the owner acts on); reuse
`epic.ParseRef` (rejected — it parses
`owner/name#N` refs, not a bare repo, and bounds
neither charset nor length); rely on GitHub to
reject bad paths (rejected — the bad value has
already reached a URL by then).

**Risks**: over-strict bounds could refuse a
name GitHub accepts (mitigated: the charset is
exactly GitHub's allowed characters with
conservative length caps, and widening later is
backward-compatible; refusing is fail-closed, so
the failure is visible, not silent).

## Risks / Trade-offs

- **In-memory in-flight state is lost on
  restart** → Mitigation: acceptable per
  non-goal; the in-flight RPC also drops, and
  D2's detection is stateless — the first retry
  after a restart reconciles any orphan piece or
  epic.
- **Detection adds a GitHub read per
  deterministic-title POST** → Mitigation: at
  most two reads per wrap-up attempt, an
  owner-initiated action that is rare next to
  polling; the reads go through the existing
  `rest` seam.
- **Timeout with a POST in flight can race
  read-your-writes visibility** → Residual risk:
  a retry that starts immediately after a timeout
  return could in principle read before the
  server records the piece. The window is
  seconds; the owner's retry is human-scale, and
  the failure mode falls back to the pre-fix
  behavior for that one attempt only. Accepted.
- **Proto field risks stale-while-publishing**
  → Mitigation: cleared on the `h.update` right
  after `d.WrapUpRelease` returns, so the next
  snapshot poll drops it; worst case is one stale
  snapshot frame where the button stays disabled
  briefly.
- **Marker clear vs enrollment race** →
  Mitigation: enrollment happens under `d.mu`;
  the deferred clear of `wrappingUp` is also
  under `d.mu`, and FR-001's enrolled-epic check
  takes over the moment enrollment lands, so
  there is no window where neither guard sees
  the repo while an epic exists.
- **Detection's 10-page cap blocks wrap-up on
  repos with more than 1,000 open issues** →
  Residual risk: the cap is what keeps the lookup
  bounded (AGENTS.md budget rule); a repo past it
  fails closed with an error naming the cap. The
  operational recovery is manual issue hygiene
  (close stale issues); a search-API optimization
  is reserved as future work if the cap ever
  bites. Accepted.

## Migration Plan

No data migration. Deploy the hub; clients pick
up the new snapshot field on next poll. Older
clients ignore the field. Rollback is a hub
revert; detection is additive to the wrap-up
path and disabling it restores the pre-fix retry
behavior.

## Open Questions

None — the piece-detection query shape (list
issues filtered by title vs search) is
implementation detail that does not change the
requirement surface; it is resolved during tasks
when the seam is chosen, and either shape
satisfies FR-003.
