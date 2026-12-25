# Design

## Context

`gh-hud epic <url>` already enrolls an epic by
delegating to `hub.Backend.EnrollEpic`. That path is:

- `internal/epic.ParseRef` validates `owner/repo#N`
  or a GitHub issue/PR URL
- `internal/dispatch.Dispatcher.EnrollEpic` checks the
  hub's dispatch ownership (`d.owns()`, the follower
  guard) and duplicate enrollment, appends the epic
  with `StateReading` and starts the supervisor read
- the read runs in the background: when the hub's
  token can't read the issue, `readEpic` sets the
  epic's state to `error` with the reason — the same
  asynchronous failure the CLI shows
- `internal/hub.Hub.EnrollEpic` publishes the new
  snapshot
- the Connect API (`internal/api/server.go:
  Server.EnrollEpic`) and CLI (`cmd/gh-hud/epic.go`)
  are thin clients over the hub

The MCP server (`cmd/gh-hud/mcp.go:
newMCPServer(lh *lazyHub, readOnly bool)`) registers
19 tools through `mcp.AddTool` against a `hubCaller`
interface bound to `api.Client`. It already obeys
AGENTS.md: clients talk only to the hub; new behavior
goes in `hub.Backend` with a `hubtest.Fake` update.
See proposal for why a new MCP enrollment tool is
wanted; this doc covers how to add it.

## Goals / Non-Goals

**Goals:**

- One new MCP tool, `hud_epic_enroll`, that is the MCP
  analogue of `gh-hud epic <url>`: same ref forms,
  same hub path, same errors, idempotent on re-enroll.
- Return the epic's post-enroll state (ref, whether
  already enrolled, hub state, plan id when present)
  without blocking for the supervisor.
- Keep approvals/gates human-only: no tool for them,
  and the tool's description says so explicitly.
- Stay inside the existing layering: MCP as client,
  hub/dispatcher as owner of enrollment logic.

**Non-Goals:**

- Approving plans, clearing gates, merging, cutting
  releases, or any new MCP approval tool.
- Un-enrolling or editing epics through MCP.
- Changing supervisor planning (`internal/epic`,
  `internal/dispatch/epics.go`) or how snapshot epics
  are rendered.
- Accepting a caller-supplied piece list; pieces keep
  coming from sub-issues as today (the proposal's out
  of scope).
- Changing the Connect API or proto for this work;
  MCP calls the hub through `hubCaller`, not the
  Connect service.

## Decisions

### D1 — MCP tool is a thin hub delegation, like other act tools

**Decision**: Add `EnrollEpic(ctx, target string)
(string, error)` to `hubCaller` and implement
`hud_epic_enroll` by calling it through the existing
`call` helper (timeout ~30s, `lazyHub` reconnect). The
tool does not reimplement enrollment; the dispatcher
owns duplicate checks and state transitions. The MCP
layer only parses the input for an early field error,
then forwards the canonical target.

**Why**: Matches `hub_dispatch`, `hud_queue_add`,
`hud_refresh`, etc., which all delegate to `hubCaller`.
Keeps the single source of truth for "already
enrolled" in `dispatch.EnrollEpic`; avoids drift
between CLI and MCP enrollment paths. Satisfies
`AGENTS.md` layering and the `TestUIStaysAClient`
expectation.

**Alternatives**: Call GitHub directly from MCP
(rejected: bypasses hub, duplicates auth and
enrollment state). Add a new Connect RPC and have MCP
call it (rejected: extra surface for no new hub
behavior; MCP already has `api.Client` as hubCaller).

### D2 — Input is a single `ref` string, validated with ParseRef

**Decision**: Tool input is `{"ref": string}` with a
JSON Schema description "the epic: `owner/repo#N` or
its GitHub issue URL". Validate with
`epic.ParseRef` (or a small `normalizeRef` wrapper as
other ref-taking tools do) for syntax, plus the
case-action input bounds: non-empty, at most 512
characters, free of control characters, and URL
forms resolving to github.com (which `ParseRef`'s
regex already enforces). On blank, over-long,
control-character or otherwise unparseable input,
return a `*mcp.CallToolResult` error via the
framework's error return — the message quotes the
supplied value (or its defect) and states the
expected form — before any hub call. For parseable
inputs that fail at the hub (not found / not
readable), surface the hub's error verbatim with the
ref context.

**Why**: Mirrors `refArg` used by `hud_choices`,
`hud_dispatch`, etc., and reuses the existing parser
that `cmd/gh-hud/epic.go` and `dispatch.EnrollEpic`
already rely on. Keeps validation consistent across
surfaces.

**Alternatives**: Separate `repo`+`num` fields
(rejected: diverges from every other ref tool and from
issue #916's `owner/repo#N` or URL wording). Allow
repo-only (rejected: epic identity is always repo#N).

### D3 — Return post-enroll state by refetching the snapshot

**Decision**: After `EnrollEpic` returns (whether newly
enrolled or `already enrolled` error), fetch the
snapshot (`Fetch`/`snapshot` helper) and locate the
epic by canonical ref (`epic.Ref(repo, num)`). Return:

```
{
  ref: "owner/repo#N",
  already_enrolled: bool,
  state: "reading" | "planned" | "approved" | "error" | "closed",
  plan_id: string | null,
  error: string | null,
  message: string
}
```

`already_enrolled` is true when the hub returned
"is already enrolled"; the response is still success
with that flag, not an error. `state`, `plan_id` and
`error` come from the `snapshot.Epics` entry
(`Epic.State`, `Epic.Plan.ID`, `Epic.Error`).
`message` is the human-readable summary ("enrolled;
reading its plan takes a few minutes" vs "already
enrolled" vs the epic's error reason). If the
snapshot fetch fails or the epic is missing from it,
return an error naming the ref that says the
enrollment succeeded but its state could not be read
— never a partial response (fail closed). The tool
does not wait for planning to finish; callers poll
`hud_status` if they want the plan later.

**Why**: Satisfies "returns the epic's state after
enrolling: reading, or the plan id once the supervisor
produces one" from issue #916. Refetching is what
`epicFinish` does today to render epics; no new
backend method is needed.

**Alternatives**: Have `EnrollEpic` return full epic
(rejected: would change `hub.Backend` and Connect
contract for an MCP-only need). Have tool return only
ref (rejected: misses the state/plan detail the issue
requires). Poll inside the tool until plan appears
(rejected: minutes-long tool call, contrary to MCP
tool timeout guidance).

### D4 — Read-only gating and tool description boundary

**Decision**: Register `hud_epic_enroll` only when
`readOnly == false`, in the same `if readOnly {
return s }` block as `hud_dispatch` etc. Tool
description explicitly states: enrolling only starts
planning; approving the plan and clearing gates stay
with Jay; there is no MCP tool for either. This
mirrors `mcpInstructions` ("Approvals stay with Jay:
there are no tools to approve supervisor proposals or
epic plans, clear gates...") and extends it to the
tool level.

**Why**: Keeps the read-only MCP server safe (the
issue's tool is act-type, so it belongs behind the
gate). Makes the human-gate invariant discoverable
from the tool itself, not just top-level
instructions.

**Alternatives**: Register in read-only with error on
call (rejected: clients should not advertise what they
refuse). Omit the boundary from description (rejected:
fails FR-006 and the issue's explicit requirement).

### D5 — Errors: quote the input, surface the hub's refusal

**Decision**: For syntax and bounds failures, error
text is of the form `"<input>" isn't owner/repo#N or
an issue URL`, with a length or control-character
reason when a bound is what failed. For hub failures
(`already enrolled` is handled as success above),
surface the hub's error verbatim with the ref: the
follower guard and any other synchronous refusal name
the ref and quote the hub's reason. An unreadable or
missing issue is not a synchronous refusal — the hub
enrolls it and its background read records the
failure in the epic's `error` state, which this tool
reports whenever it is known and which `hud_status`
shows. No token material is logged. Validation runs
before `nameguard` or any GitHub call.

**Why**: Matches `epic.go` CLI messages and
`dispatch epics.go` errors already tested, and keeps
the tool's error surface identical to what the hub
can actually refuse synchronously. Keeps tool errors
actionable for the agent.

## Risks / Trade-offs

- **Ref parsing edge URL forms** -> Mitigation:
  reuse `epic.ParseRef`; add test cases for issue
  URL with trailing slash, `github.com` vs `www.`,
  `#N` shorthand, and reject commit/PR-diff URLs.
  No new parser to maintain.
- **Plan not yet visible after enroll** -> Mitigation:
  response documents `state: reading` vs `plan_id` null
  clearly; callers are told to check `hud_status`
  later. No polling avoids timeout surprises.
- **Duplicate enrollment as error vs success** ->
  Mitigation: per FR-002/issue spec, already-enrolled
  is success with `already_enrolled: true`, not a tool
  error. Caller can branch without error handling.
  Matches `internal/dispatch/epics.go` behavior
  (returns "is already enrolled" string, which MCP
  maps to the flag).
- **Read-only users expect the tool** -> Mitigation:
  document that `-read-only` omits act tools including
  this one; MCP client tool list is the signal.
- **Scope creep into approvals** -> Mitigation: tool
  description plus `AGENTS.md` layering review; no
  `ApproveEpic`/`ClearEpicGate` on `hubCaller` for
  MCP, and review will flag any addition.

## Migration Plan

1. Implement MCP tool and `hubCaller.EnrollEpic`
   wiring; add tests; `make fmt`, `make proto` N/A
   (no proto change), `make ci` (`go vet`, `go test
   -race -shuffle=on ./...`).
2. Deploy with normal hub rollout; no migration or
   flag. Old clients ignore the new tool; new clients
   against an old hub simply do not see it.
3. Rollback: revert the tool registration; enrolled
   epics remain enrolled (state is on the hub).

## Open Questions

None — issue #916 scopes the tool fully and the
existing `EnrollEpic` path answers the remaining
questions. Any follow-up (e.g., filtering `hud_status`
epics) is a separate change.
