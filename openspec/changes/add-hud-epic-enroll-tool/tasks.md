# Tasks

## 1. Contract and test scaffolding

- [x] 1.1 Confirm the tool contract is recorded in the
  change's own spec —
  `openspec/changes/add-hud-epic-enroll-tool/specs/mcp-epic-enroll/spec.md`
  carries the tool name, the input schema `ref` with
  its bounds, the response shape, the read-only
  omission and the description boundary — and verify
  `grep -R hud_epic_enroll openspec/changes/add-hud-epic-enroll-tool/specs/`
  finds it.

- [x] 1.2 Add failing tests in
  `cmd/gh-hud/mcp_test.go` for `hud_epic_enroll`
  covering a new enrollment, a repeat enrollment
  (already enrolled), a bad ref that is not
  `owner/repo#N` nor a URL, an over-long ref (over 512
  characters), a ref containing a control character,
  a hub that refuses synchronously (the follower
  guard), and a snapshot fetch that fails after
  enrollment; plus a test that `hud_status` after
  enrollment shows the epic and that the tool is
  absent when `newMCPServer(..., readOnly=true)`;
  verify `go test -run TestMCP.*Enroll -count=1
  ./cmd/gh-hud` fails (or reports missing tool) before
  the tool exists.

## 2. MCP tool implementation

- [x] 2.1 Extend `hubCaller` in `cmd/gh-hud/mcp.go`
  with `EnrollEpic(ctx context.Context, target string)
  (string, error)` and extend `lazyHub`/test fakes to
  satisfy it; verify `go vet ./cmd/gh-hud` passes.

- [x] 2.2 Implement `hud_epic_enroll` in
  `cmd/gh-hud/mcp.go:newMCPServer` — input type
  `epicEnrollArgs{Ref string}`, output type with
  `ref`, `already_enrolled`, `state`, `plan_id`,
  `error`, `message`; validate `ref` with
  `epic.ParseRef` plus the bounds (non-empty, at most
  512 characters, no control characters) for an early
  field error before any hub call, call
  `hubCaller.EnrollEpic` via the existing `call`
  helper (30s timeout) with the canonical target,
  map the hub's "is already enrolled" error to success
  with `already_enrolled: true`, resolve
  `state`/`plan_id`/`error`/`message` from a snapshot
  `Fetch` by canonical ref — returning an error naming
  the ref when the fetch fails or the epic is absent
  (fail closed) — and register only when
  `readOnly == false` (after the `if readOnly { return
  s }` gate, with `acts(false)` annotations) with the
  description from FR-006; verify `go vet
  ./cmd/gh-hud` passes and the phase-1.2 new-enroll,
  bad-ref, bounds and read-only-absence tests pass.

- [x] 2.3 Wire error wording so blank/bad-ref errors
  quote the supplied value and state the expected form
  (`owner/repo#N` or issue URL), and hub
  not-readable errors surface as tool errors naming the
  ref; verify `go test -run TestMCP.*Enroll -count=1
  ./cmd/gh-hud` now passes for the new-enroll and
  bad-ref cases added in 1.2.

## 3. Post-enroll state and idempotency

- [x] 3.1 Assert the post-enroll state semantics
  (phase 2 implements the mechanism; this task owns
  the assertions): a new enrollment returns `state:
  "reading"` with no plan id; a repeat enrollment
  returns `already_enrolled: true` plus the current
  `state`/`plan_id`/`error` without creating a
  duplicate; a re-enroll after the supervisor
  produced a plan returns the plan id; an epic whose
  read errored returns its `error` detail; verify
  `go test -run TestMCP_Enroll -count=1 ./cmd/gh-hud`
  passes for both the new-enroll-post-state and
  repeat-enroll-post-state subtests.

- [x] 3.2 Confirm `hud_status` shows the enrolled epic
  after the tool succeeds (it already renders
  `snapshot.Epics`) and add the integrated assertion
  in `mcp_test.go` that after a successful
  `hud_epic_enroll` call, a `Fetch`/`hud_status` view
  contains the epic ref; verify
  `go test -run TestMCP -count=1 ./cmd/gh-hud` passes.

## 4. Docs, contract and CI

- [x] 4.1 Update `README.md` MCP tool list to include
  `hud_epic_enroll` (short line with ref form and link
  to contract) and add an Unreleased entry in
  `CHANGELOG.md` describing the new tool and its
  human-gate note; verify `make fmt` (gofmt) diff is
  clean.

- [x] 4.2 Run `make ci` (tidy, lint, test, vuln) and
  confirm the change passes with no new `go vet`
  warnings and that `internal/hub/hubtest.Fake`
  still satisfies `hub.Backend`; fix any failures
  before marking this group done.
