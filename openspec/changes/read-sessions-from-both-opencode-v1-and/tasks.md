# Tasks

## 1. Fixture capture and shared parsing harness

- [x] 1.1 Capture v2 fixtures from pinned binary
      and verify they parse — run the pinned
      `opencode` v2 binary, record the pin per
      design D5 (binary version, commit SHA or
      SHA256 checksum, and each fixture's
      SHA256 in
      `internal/dispatch/testdata/pin.json`),
      and produce
      `internal/dispatch/testdata/opencode-v2-*.json`
      for session-list and export shapes covering
      each spec scenario, and verify `go test
      ./internal/dispatch -run TestV2FixturesParse`
      passes (new test loads every v2 fixture
      without error) and a fixture-integrity
      test fails when a committed fixture's
      SHA256 drifts from the recorded pin.

- [x] 1.2 Add version-dispatched decoders for
      `rawSession` in `internal/dispatch/dispatch.go`
      and verify round-trip — add v2 struct tags
      / custom `UnmarshalJSON` that populates
      canonical `rawSession` fields from either
      v1 or v2, keep v1 tags untouched, and
      verify `go test ./internal/dispatch
      -run TestRawSession` passes for both v1
      and v2 fixtures.

## 2. Version at point of use

- [x] 2.1 Extend `internal/dispatch/ocversion.go`
      to key by machine+user and expose
      `majorFor(Machine) int` at point of use
      and verify TTL refresh and fail-closed —
      change `ocVersionEntry` key to include
      machine+user principal, refresh when
      stale (>5m) or missing during a session
      call, and verify `go test
      ./internal/dispatch -run TestVersionAtUse`
      shows a shared host with one v1 user and
      one v2 user is distinguished and a
      failed or unparseable version probe
      makes the session read unknown — never
      parsed with a stale version, never ok.

- [x] 2.2 Make `listSessions`/`scanDir` in
      `internal/dispatch/dispatch.go` use the
      versioned decoder and verify lookup and
      fail-closed — call `majorFor` at the
      listing site, dispatch to the correct
      `rawSession` decoder, and verify `go test
      ./internal/dispatch -run TestFindSession`
      finds the dispatched session on v2
      fixtures, `TestSessions` still passes,
      and a session list in a shape neither
      decoder handles reports unknown — never
      an empty or partial list treated as fact.

## 3. Export behaviours on v2 (finish.go)

- [x] 3.1 Add v2 decoder for `exportedSession`
      in `internal/dispatch/finish.go` with
      fail-closed on unknown shape and verify
      `judgeSession` — add additive v2 fields,
      return typed `errUnknownShape` when JSON
      matches neither decoder, map it to
      `outcome` unknown never ok, and verify
      `go test ./internal/dispatch
      -run TestJudgeSession` passes for v1+v2
      and `TestUnknownShapeIsUnknown` fails
      closed.

- [x] 3.2 Make `childSessions` accept both
      `task` and `subagent` tool names and
      validate extracted ids in
      `internal/dispatch/finish.go` and verify
      — route the tool-name check through the
      shared `isTaskTool` predicate (design
      D4), keep dedup/order/background
      filtering, validate each extracted
      `sessionId` against the `ses_[A-Za-z0-9]+`
      shape (the `sessionID` regexp) and drop
      invalid ids with the reason recorded,
      and verify `go test ./internal/dispatch
      -run TestChildSessions` passes for v1
      `task` and v2 `subagent` fixtures and
      rejects an invalid-id fixture.

- [x] 3.3 Make `lastQuestion` and
      `subagentQuestions` work on v2 in
      `internal/dispatch/finish.go` and verify
      — ensure `autoQuestionMeta` extraction
      works on v2 parts and walk the v2
      `sessionTree` children, and verify
      `go test ./internal/dispatch
      -run TestLastQuestion|TestSubagentQuestions`
      passes including humanNeeded propagation
      from a v2 child.

- [x] 3.4 Ensure final message, model, and
      session-error paths work on v2 in
      `internal/dispatch/finish.go` and verify
      — wire v2 `info.role`/`finish`/`error`
      and `providerID`/`modelID` through the
      existing `judgeSession` branches, and
      verify `go test ./internal/dispatch
      -run TestJudgeSessionSummary|TestModel|
      TestSessionFailed` passes on v2 exports.

## 4. Usage on v2

- [x] 4.1 Add v2 support in
      `internal/dispatch/usage.go` and verify
      — make `usageSession` / `(*RunUsage).add`
      and `sessionTree` handle v2 token and
      tool shapes (both tool names through the
      shared `isTaskTool` predicate, design
      D4), keep
      `maxUsageSessions`/`maxUsageBudget`
      behaviour, and verify `go test
      ./internal/dispatch -run TestUsage|
      TestRunUsage` passes for v2 fixtures and
      partial handling is preserved.

## 5. Integration and v1 preservation

- [x] 5.1 Add integration coverage for the
      five behaviours on v2 and verify —
      in `internal/dispatch/finish_test.go` and
      `usage_test.go` add table tests that
      drive `findSession`/`judgeSession`/
      `lastQuestion`/`childSessions`/`readUsage`
      through real v2 fixtures and verify
      `go test ./internal/dispatch -run TestV2`
      passes end-to-end.

- [x] 5.2 Guard v1 fixtures and run the full
      suite and verify `make test` clean —
      confirm no existing file under
      `internal/dispatch/testdata/opencode-*.json`
      for v1 was edited, add a regression check
      that loads every v1 fixture unchanged,
      and verify `go test -race -shuffle=on
      ./internal/dispatch` and `make ci` (lint,
      vet, vuln) pass.

## 6. Docs and handoff

- [ ] 6.1 Record the pinned v2 version and
      update change notes and verify —
      confirm the pin recorded per design D5
      (the canonical provenance record) and
      add the capture steps to `CHANGELOG.md`
      under `[Unreleased]`, and verify
      `openspec validate --strict` passes with
      the new
      `openspec/changes/read-sessions-from-both-opencode-v1-and/specs/dispatch-opencode-compat`
      delta.

