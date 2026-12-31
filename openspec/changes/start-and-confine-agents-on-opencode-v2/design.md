# Design

## Context

Dispatch today exports
`OPENCODE_PERMISSION` in `herdrPaneReady`
(`internal/dispatch/herdr.go`) and builds
`OPENCODE_CONFIG_CONTENT` in
`internal/dispatch/agentsetup.go`. v1 asks
before leaving the project; v2 allows it by
default and may interpret that variable
differently, silently dropping confinement.
The opencode TUI and headless invocation also
change shape in v2. See `proposal.md` Why for
motivation and `specs/dispatch-v2-confinement/`
for required behaviours.

Current constraints:
- The fleet stays on v1; this change only
  enables a v2 dispatches that are correctly
  confined.
- Tests must run against a real pinned v2
  binary, via the `opencode-v2` wrapper, the
  v2 container image, or CI. Never replace a
  user's `opencode`.
- herdr can report a v2 pane as idle while a
  background subagent still runs (herdrdev/
  herdr#4511). Completion must not close a
  pane in that state.

## Goals / Non-Goals

**Goals:**

- Provide a v2-equivalent sandbox so agent
  and subagents are denied outside the
  checkout, with an integration proof.
- Decide allow or deny for each new v2 tool:
  session, worktree, `opencode_api`,
  `execute`.
- Map `OPENCODE_CONFIG_CONTENT`,
  `OPENCODE_CONFIG_DIR`, and
  `OPENCODE_DISABLE_PROJECT_CONFIG` to their
  v2 equivalents for dispatch and
  supervisor.
- Keep headless, TUI, attach, and transcript
  working on v2.
- Refuse dispatch when confinement cannot be
  set up, and treat a run as finished only
  with its subagents.

**Non-Goals:**

- Bumping the fleet's plugin pins or changing
  v1 behaviour (epic #1105 rules).
- Adding new agent capabilities or changing
  the opencode model choice.
- Covering other epic #1105 pieces; they are
  separate runs.

## Decisions

### D1 — Probe v2 permission model before using it

Do not assume `OPENCODE_PERMISSION` works on
v2. On startup, run a confined probe against
the pinned v2 binary: deny must be observed
for an external path and again for a
subagent's tool call. There is one cache, not
two: `ocversion.go`'s existing per
machine+user cache is extended to a per
machine+user+version key whose entry carries
both the version verdict and the confinement
probe verdict, so a shared host's v1 and v2
users never reuse each other's result and no
manual alignment between two caches exists.
The entry follows `dispatch-opencode-compat`'s
staleness contract: a 5-minute TTL,
refresh-before-use (a stale entry is re-probed
before any dispatch relies on it), and a
fail-closed default — a missing or unreadable
entry re-probes, and a failed probe marks the
machine unconfined.

Alternative considered: blindly export the
same JSON on v2 (rejected — silent sandbox
loss). Shape-sniffing the permission schema
(rejected — fragile across v2 minors).

### D2 — Export v2 permission via v2's config

Research recorded from the v2 docs and the
pinned binary: v2 enforces permissions from
config files — `.opencode/opencode.json(c)` at
the project root, `~/.config/opencode/opencode.json(c)`
globally, `/etc/opencode` system-wide — as a
`permissions` array of `{action, resource,
effect}` rules where the last matching rule
wins and an unmatched action defaults to ask;
`policies` entries (`tool.use` with resources
like `external_directory:*`) are binary, never
prompt, and only tighten; v1 config files
still load, normalized in memory.
`external_directory` is allowed by default on
v2, so the v1 posture is written explicitly:
an `external_directory` rule for `*` set to
deny plus the same `/tmp/**`,
`/private/tmp/**`, `/var/tmp/**`, and
`/var/folders/**` allowances v1's
`dispatchPermission` map carries. The v1
`OPENCODE_PERMISSION` env var is not
documented in v2; the probe (task 1.2)
decides at runtime whether v2 still honours
it, fail-closed — if it cannot be verified,
dispatch is refused (FR-007). If v2 honours
`OPENCODE_PERMISSION`, keep it; otherwise the
config file is the mechanism. `paneSetup` in
`herdr.go` gains a `v2PermissionExport(dir)`
branch keyed by detected major from
`ocversion.go`, mirroring how session parsing
already dispatches by major. The export is
verified in-pane before `agent start`: the
shell round-trip that today waits for
`ghhud-*-ready` will also assert the v2
permission is active, failing into the
refuse-dispatch path when it is not.
Whatever mechanism carries the deny list,
the deny decision itself is made on
resolved, absolute, symlink-expanded paths
(rejecting `..` traversal and
checkout-internal symlinks that resolve
outside), per `dispatch-v2-confinement-FR-001`.

v2 custom subagents carry their own
permissions, not a subset of the parent's, so
inheritance is not assumed: the deny list
lives in the config file every opencode
session in that project loads — primary and
subagent alike — and the probe (task 1.2)
asserts the subagent's denial against the
real binary rather than trusting inheritance.

Amendment (post-review, owner decision): the
config file is written hub-side, not in the
checkout. The hub writes one
`opencode-config-*.json` outside the checkout —
0600, untracked, never logged — carrying the
deny list and the dispatch's instructions in one
document, and verifies it embeds the deny-all
needle before anything points `OPENCODE_CONFIG`
at it. The pane line greps that hub-written file
at export time; a missing needle answers
`ghhud-*-noconfine` and the dispatch refuses, so
a permissive config the checkout presents can
neither spoof nor override the exported deny
rules — the probe's project-config-competition
scenario proves that against the real binary.
Two consequences this amendment firms up: a
remote v2 dispatch refuses where its pane line is
built (the hub cannot write into a foreign
checkout, and the symlink scan cannot reach it),
and the confinement probe runs its scenarios
through the same `OPENCODE_CONFIG` mechanism —
the instructions file must actually load, and the
agent it instructs must still be denied.

Amendment (post-review, round 2): a failed
opencode version probe refuses the launch on
every runner. The local runner and supervisor
runs had kept a major-1 fallback on probe
failure, which built the v1 shape — v1 argv,
`OPENCODE_PERMISSION`, no confinement gate — on
a machine that may be running v2, the exact gap
FR-007 exists to close. `majorFromProbe` now
fails closed like `majorFor`, which the herdr
path already used; D1's "a failed probe marks
the machine unconfined" holds everywhere.

Amendment (post-review, round 7): the launch
gates probe the version fresh; the TTL cache
serves reads, not launches. D1's staleness
contract — "refresh-before-use (a stale entry
is re-probed before any dispatch relies on
it)" — held only for entries the cache
considered stale: a fresh entry was served to
the herdr launch gate as-is, so a v1→v2
upgrade on a running hub left a window up to
the TTL where every herdr dispatch built the
v1 pane line — no confinement probe, no pin
check — against the now-v2 binary, which
default-allows external paths. A session read
fails closed on a stale shape at decode time,
which is the failure mode the cache was built
for; a launch fails open on a stale major.
`majorAtLaunch` probes fresh on every launch
(one `opencode --version` locally, one ssh
round trip remotely, per dispatch) and caches
its answer, so display and session reads see
what the launch learned; `majorFor` keeps the
TTL for session and export reads, where a
wrong shape fails closed at decode.

Amendment (post-review, round 9): the
confinement verdict cache carries this
decision's version key. It was keyed by
machine and binary path alone, so a binary
swapped in at the same path inside the TTL —
a package upgrade, a manual reinstall, the
machine-supply task this change itself
anticipates — inherited the previous binary's
Confined verdict without the pin check
(FR-010) or the probe: both run only on the
cache-miss path. The key is now machine,
binary path, and the freshly probed version;
`majorAtLaunch` returns the version it just
probed and both launch gates pass it in (the
local gate re-parses the same output
`majorFromProbe` validated), so a swapped
binary misses the cache and re-proves, and
the key adds no probe of its own. A
within-major swap (2.6.7 → 2.6.8) misses too:
the key carries the version string, not the
major.

Amendment (post-review, round 10): the live
traversal fixture now carries literal `..`
segments. Both the probe's scenario builder
and the live test built the escape path with
filepath.Join, whose Clean resolves the dots
lexically — the path collapsed to /etc/hosts
(exactly the primary-deny scenario's external
path) before the binary's permission layer
ever saw a traversal-shaped input, so the
"traversal" scenarios silently re-tested the
direct external read while this decision's
FR-001 claim said the live tests prove the
`..` class. One raw-concatenation helper
(v2TraversalEscapePath) feeds the builder, the
live test and the hermetic layout contract,
and the layout contract additionally asserts
the emitted path carries a literal `..`
segment so a Join regression fails hermetically.
The fixed live suite passes against the pinned
binary: the exported deny rules deny the
traversal-shaped path and, without them, the
same path reads.

### D3 — Explicit new-tool policy

Each new tool gets a single allow or deny
entry in code (`internal/dispatch/herdr.go`
or a new `v2policy.go`). The policy is
rendered into the v2 permission payload so
OpenCode itself denies the tool; there is no
separate gh-hud interceptor. Unknown tool
names fail closed. The four decisions,
recorded from research against the pinned v2
binary and a live v2 server:

- **session** (`opencode_session_create`,
  `opencode_session_interrupt`,
  `opencode_session_move`,
  `opencode_session_prompt`,
  `opencode_session_rename`) — **deny**.
  gh-hud owns the session lifecycle over the
  server API; `opencode_session_move` takes
  an absolute directory and would relocate
  work outside the checkout, and
  `opencode_session_prompt` starts work the
  dispatcher does not account for.
- **worktree** (`worktree_create`,
  `worktree_list`, `worktree_remove`) —
  **deny**. gh-hud manages its own checkout
  and worktree lifecycle; `worktree_create`
  could materialize a working tree with its
  own permission config outside gh-hud's
  control, and `worktree_remove` destructively
  deletes one.
- **`opencode_api`** — **deny**. It is a
  generic HTTP client for the opencode server
  API (method, URL, body); through it an agent
  reaches `/api/shell`, `/api/fs/write`, and
  the rest of the privileged server surface,
  bypassing tool-level confinement. v2's own
  Code Mode setup pushes
  `{action: "opencode_api", resource: "*",
  effect: "deny"}` as its default; gh-hud
  adopts the same posture.
- **execute** — **deny**. Code Mode is not
  part of a gh-hud dispatch; denying
  `execute` keeps the tool surface explicit
  and matches v2's own behaviour of removing
  Code Mode when `execute` is denied.

The decisions and their rationale also live
in the policy file as comments so review can
see them together.

Alternatives: leave to OpenCode defaults
(rejected — violates requirement that each is
explicitly decided).

### D4 — Config env mapping via version dispatch

`agentsetup.go`'s `paneExports()` and
`localEnv()` already build
`OPENCODE_CONFIG_CONTENT`. For v2, they will
branch on major: when the legacy env is not
honoured, use the v2 equivalent discovered
from `opencode --help` and the v2 docs, with
a probe that the agent actually loads the
expected instruction file. When v2 honours
both the legacy env and its replacement, the
v2 mechanism takes precedence and the legacy
env is not exported alongside it (FR-004).
`supervisor_run.go`
reuses the same mapping for its config dir
and disable-project-config flag. A missing
or unrecognised v2 env fails the setup step
and routes to the refuse-dispatch path.

### D5 — Keep headless and TUI behind version dispatch

TUI launch in `tui.go` (`tuiStartCommand`,
`agentArgs`, `tuiReadyScript`) will acquire a
v2 variant: v2's server flags and port
handshake differ, so those functions branch on
major, reusing the shared `herdr` framing.
Headless `opencode run` similarly dispatches.
Attach and transcript opening are unchanged
at the gh-hud API layer; only the underlying
`opencode export` / session lookup path
changes, already partly handled by the
v1/v2 `decodeSessions` work. A single
integration test drives headless, TUI,
attach, and export on the pinned v2 binary.
The v2 TUI/headless server preserves v1's
authenticated, non-widened binding posture
(FR-005).

### D6 — Subagent-aware completion for v2

`observeAgents` in `tui.go` today drives TUI
completion, and `finish.go` owns headless.
On v2, both consult a `subagentsActive`
check: list children via `sessionTree` or the
v2 subagent API and treat idle as live while
any child is still running. Liveness is
bounded per FR-008: an unreachable or hung
child is terminalized after a configurable
orphan bound (default 30 minutes, validated at
setup — zero, negative, or above the 24-hour
cap refuses the dispatch) with cancellation
propagated, preserving the primary agent's
recorded work. The liveness check, subagent
spawn, and the reap share one lock, so a pane
found closed between the check and the reap
resolves as a terminal outcome, never as an
orphan-bound expiry. This directly
addresses herdr#4511 without changing the
herdr contract; if herdr later fixes the idle
report, the check remains a safe no-op.

Amendment (post-review, round 10): the gate's
per-run state follows the TUI busy mark's
delete-on-finish discipline. The in-flight
liveness mark was flipped back to false and
left in the map, and the orphan clock was
deleted only on the gate's own three settled
outcomes — a run finished or cancelled by a
path the gate never sees (the TUI finisher,
the re-read applier, uncancel) leaked both
entries, and every v2 run through the gate
left a permanent key: a hub that runs all day
accumulated one entry per dispatch. The
liveness mark is now deleted when its read
settles (the clock keeps running in the
unreadable case, which is the bound's whole
point), and every tuiBusy delete site also
clears the gate's state for the same run key.

Amendment (post-review, round 3): the gate's
`opencode api` calls are measured, not
analogous. Against the pinned binary, the v2
api command without `--standalone` starts and
waits on the shared background service — a
lasting side effect a dispatch machine must
not grow — so the liveness reads and the
orphan-bound interrupt carry `--standalone`
like every other hub-side v2 CLI call, pinned
by a live-binary test. The interrupt is
bounded by the gate's 30s subprocess bound: it
gates the reap (finishRecord, which clears the
busy mark, runs only after it returns), so a
hung cancellation call must not wedge the
checkout open until the hub restarts. And the
gate is owner-visible (constitution III): a
hold, a failed read, the bound's expiry, and a
failed interrupt each log with their reason,
so no 30-minute wait looks like a stuck pane.

Round 4 tightened one more leg of the same
gate: a headless run reaches it with no
session id, and the lookup that resolves one
now treats a listing that cannot be read as
unreadable — held to the bound like a liveness
read that cannot — instead of collapsing into
"no session" and reaping early. Only a lookup
that reads clean and finds nothing is a
genuine no-session terminal; `finishRecord`
keeps its own fail-closed miss reason for the
record either way (FR-002).

### D7 — Refuse dispatch on unconfined machine

The entry point in `dispatch.go` that today
checks busy/dirty/sync will first verify
confinement setup. On failure it returns a
typed error containing the probe reason, sur-
faced in the dispatch note and the herdr
pane's status, so the owner can see why the
machine was refused. No partial setup is
retried silently.

Amendment (post-review, round 5): that
visibility is two-channel. The surfaced
refusal stays FR-007-redacted — a probe
error that is not redacted by
construction collapses to the fixed
"confinement probe could not run" step,
because its raw text carries the binary's
absolute path — and the raw cause is
logged hub-side through d.logger()
before the collapse, the same
constitution-III pattern as the v2
subagent gate's failed liveness reads
(D6): redacted, never undiagnosable.

## Risks / Trade-offs

- [v2 permission field wrong] → Mitigation:
  integration probe against the pinned binary
  proves deny for agent and subagent; pin is
  checked in testdata.
- [herdr idle while subagent lives] →
  Mitigation: completion checks child's live-
  ness via session tree, not pane status
  alone.
- [v2 config env silently ignored] →
  Mitigation: verify loaded instructions in
  the dispatched session's export; fail setup
  when absent.
- [TUI protocol drift] → Mitigation: version-
  branched `tuiReadyScript`/`agentArgs` with
  a v2-specific readiness probe; failure
  routes to refuse-dispatch.
- [Fleet still v1, mixed hosts] → Mitigation:
  per-machine+user major cache (existing
  `ocversion.go` pattern) keeps v1 and v2
  hosts from blurring.

## Migration Plan

- Pin v2 binary version in PR description and
  `internal/dispatch/testdata/pin-v2-confinement.json`
  (a new file namespaced to this change; the
  sibling `dispatch-opencode-compat` change
  owns `pin.json`). The pinned binary is
  opencode v2.6.7 — release tag v2.6.7, commit
  e78283a2217c8c7501c5b45a4687ab1781f8e8c2,
  linux-x64 tarball SHA256
  528ca8f31e1260ac12e3a1898227637fec5254fd0286f0b56dbe740b8ba87217,
  binary SHA256
  e92f7128630d206bd32ae5a8e9adfed106b1c97082ffdc591e742ae6a396d34f —
  the same artifact `pin.json` pins. Both
  checksums were verified against the release
  SHA256SUMS before anything executed, and the
  binary's raw `opencode --version` output is
  the pin's first registered fixture, so
  `TestV2Pin` fails when the pin or a fixture
  drifts.
- Fetch the pinned binary over HTTPS only and
  verify its SHA256 before execution; a
  mismatch or unverifiable fetch refuses
  execution with a FR-007-redacted reason
  (FR-010).
- Land with v1 behaviour unchanged; verify
  `make ci` and existing dispatch tests still
  pass.
- Verify v2 confinement probe passes in CI
  (v2 container) or via `opencode-v2`
  wrapper locally.
- No fleet rollout in this change; fleet pins
  wait for epic #1105's trial gate.

## Open Questions

- None that would change specs, design, or
  tasks. The permission mechanism and the four
  per-tool decisions are recorded above from
  research against the pinned binary; whether
  v2 additionally honours the
  `OPENCODE_PERMISSION` env var is decided by
  the runtime probe (task 1.2), fail-closed —
  not an open question.
