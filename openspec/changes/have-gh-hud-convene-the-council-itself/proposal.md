# Proposal

## Why

The second opinion today is only an instruction in the
supervisor prompt; nothing verifies it was asked. When the
supervisor does ask, it may use its own model, and the owner
still decides. For delegated kinds the owner wants gh-hud to
convene independent reviewers itself and act only on
unanimous agreement, otherwise escalate with the
disagreement summarized.

## What Changes

- After a supervisor proposal for a delegable kind, gh-hud
  code fans out to each configured reviewer and waits for
  their opinions. At least one reviewer MUST use a different
  vendor's model than the supervisor.
- Reviewers are blinded to the supervisor's answer: for a
  choice between options they receive the facts and the
  options only; for an epic plan they receive the plan but
  not its reasoning.
- Each reviewer has exactly one lens:
  - **Evidence** — do the facts support the proposal? Is the
    named cause the real cause or a symptom?
  - **Process** — is there a declarative source that should
    change instead? Should this be a PR? Does gh-hud already
    handle this? Who owns the repo? Is other work in flight?
- Each reviewer returns a choice, a reason, and the evidence
  locators it relied on.
- The verdict is computed in code: unanimous choice means
  agreed; any disagreement, timeout, invalid output, or too
  few reviewers goes to the owner with the disagreement in
  one line.
- Config adds a council table under `[supervisor]` (reviewers,
  lenses, timeout, vendor check) validated at load.
- Tests cover agreement, dissent, timeout, invalid output,
  too few reviewers, and fixtures for a wrong fix sharing the
  failing check's name and a threshold change presented as a
  fix.

This is one slice of epic jflowers/gh-hud#1029; other
slices are out of scope. Epic body MUST NOT be edited.
Content coverage (blog, tutorial) is deferred to the
epic level; this slice files no content issue.

## Capabilities

### New Capabilities

- `supervisor-council`: gh-hud convening independent
  reviewers after a delegable proposal, blinding, lens
  isolation, vendor diversity, and code-computed verdict
  with fail-closed escalation.

### Modified Capabilities

None. Existing supervisor, case, and config behaviors keep
their contracts; this change adds a step after them.

## Constitution Alignment

Assessed against gh-hud's constitution
(`.specify/memory/constitution.md`).

### I. The Owner Decides

**Assessment**: PASS. The council convenes only for
delegable kinds while supervisor act mode is enabled;
every other outcome — dissent, timeout, invalid output,
too few reviewers, act mode off — waits for the owner.
No auto-action opens beyond the epic's delegated kinds.

### II. Never Lose Work

**Assessment**: PASS. The supervisor's proposal is never
discarded; an `escalate` preserves it with the sanitized
one-line disagreement summary for the owner.

### III. Fail Closed, and Say Why

**Assessment**: PASS. Every failure mode (dissent,
timeout, invalid reply, short council, vendor-diversity
failure, missing allowlist) escalates with a sanitized
one-line reason.

### IV. One Hub, Many Clients

**Assessment**: PASS. Change is hub-only
(`internal/dispatch`, `internal/config`). The persisted
verdict is an additive, optional `council_verdict` field
on the case record; older case files without it still
load. Because `dispatch.Case` is both state file and
snapshot type, the field also rides the proto as the
additive, optional `Case.council_verdict` (and
`Proposal.council_verdict`) — a client that ignores it
keeps working with older and newer hubs alike.

### V. Least Access

**Assessment**: PASS. Reviewer credentials reuse the
supervisor harness's credential mechanism — never
hardcoded, logged, or persisted. GitHub-derived fields
entering prompts are validated and bounded, and council
outputs redact secret-shaped values.

### VI. Tests Prove Behavior

**Assessment**: PASS. Agreement, dissent, timeout,
invalid output, and short-council paths are pinned by
tests; blinding and lens isolation are asserted on
prompt content; both trap fixtures are exercised.

## Impact

- **Code**: new file `internal/dispatch/supervisor_council.go`
  (convene, fan-out, verdict, fixtures), changes to
  `internal/config/config.go` (council table, validation) and
  `internal/dispatch/supervisor_run.go` (hook after proposal).
  The additive `council_verdict` case field also adds
  `proto/ghhud/v1` fields plus `internal/api/convert.go`
  lines (round-trip tested, `make proto` regenerated).
- **Behavior**: delegated kinds gain a council gate; every
  non-delegated kind and every council failure still waits for
  the owner. No new auto-action beyond the epic's delegated
  kinds.
- **Tests**: unit tests in `internal/dispatch` and
  `internal/config`; no network or model calls in tests.
- **Docs**: `CHANGELOG.md` Unreleased entry plus a README
  section documenting `[supervisor.council]` — the
  reviewer table, valid lenses, the vendor-diversity
  rule, timeout and reviewer-count bounds, and the
  fail-closed one-line escalation.
