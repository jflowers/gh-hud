# Design

## Context

See proposal.md for why. Current supervisor flow in
`internal/dispatch/supervisor_run.go` runs one agent
(`askAgent`) per case, writes its proposal to
`cases.json`, and leaves the owner to approve. The second
opinion is only a prompt instruction with no code that
verifies it was asked; `SupervisorConfig.SecondOpinionModels`
is set to the supervisor's own model (see
`internal/config/config.go`).

Sibling changes under epic #1029 already added
`supervisor-answer` (bare JSON, clip summary) and
`supervisor-claude-backend` (per-kind harness). This change
adds the council gate after a proposal, without changing
what the supervisor decides or how it runs.

Constraints: no new model family, no network in tests,
reuse existing harness abstraction, keep fail-closed, and
touch only `internal/dispatch/` (new file) and
`internal/config/`.

## Goals / Non-Goals

**Goals:**

- Convene reviewers in code after a delegable proposal,
  enforce vendor diversity, blind them to the answer, and
  compute unanimous-or-escalate in code.
- Isolate lenses: Evidence vs Process, one lens per
  reviewer.
- Make every failure mode escalate with a one-line
  summary: dissent, timeout, invalid output, too few
  reviewers.
- Ship fixtures that prove the council is not name-matching
  and not threshold-gaming.

**Non-Goals:**

- Deciding which kinds are delegable; the epic's central
  allowlist owns that (this change reads it).
- A chat-agent plugin or auto-learning from past decisions
  (epic out of scope).
- Changing supervisor answer parsing, harnesses, or case
  lifecycle beyond adding a hook.
- Editing epic jflowers/gh-hud#1029's body.

## Decisions

### D1: New file `supervisor_council.go` with pure verdict

The council is a small module: `convene(ctx, proposal)`
fans out, `verdict(replies)` decides. `convene` does I/O;
`verdict` is pure and unit-tested. Alternative of putting
logic in `supervisor_run.go` was rejected: that file already
owns harness selection and retry; a new file keeps SRP and
lets tests pin verdict without a harness.

### D2: Council config under `[supervisor.council]`

```toml
[supervisor.council]
timeout_secs = 30
min_reviewers = 2

[[supervisor.council.reviewers]]
model = "anthropic/claude-sonnet-4"
lens = "evidence"

[[supervisor.council.reviewers]]
model = "openai/gpt-4o"
lens = "process"
```

Validated like `[supervisor.kinds.<kind>]`: unknown lens
warns and drops the reviewer, invalid model shape warns
(`internal/config` shared validator), never fails the load.
`timeout_secs` defaults to 30 and out-of-range values
(below 1, above the cap) fall back to the default with a
warning; `min_reviewers` defaults to 2 and values below 2
clamp to 2 with a warning. Reviewer credentials reuse the
supervisor harness's credential mechanism — never
hardcoded, logged, or persisted — and council outputs
redact secret-shaped values before logging or persisting.
Alternative top-level `[council]` was rejected: council
only exists to check the supervisor, so it lives under
`[supervisor]`.

### D3: Vendor diversity enforced at convene time

The hub compares the segment before the model's own name
(`anthropic/`, `openai/`, `gateway/team/maker/`). At least one
reviewer's vendor MUST differ from the supervisor's vendor
for that kind. If not, escalate with `too few reviewers`.
Alternative of comparing full model string was rejected:
same vendor different model is not independent.

### D4: Blinding by building two prompt shapes

`buildPrompt(kind, facts, options, plan)` has two modes:
choice kinds get facts + options + repo/check context, no
choice field; epic kind gets plan steps (not reasoning).
Both get the lens instruction. Every GitHub-derived field
is validated and bounded first: length ceilings, control
characters stripped, values embedded as data. Shared
context is built once and copied verbatim, so shared
fields are identical across reviewers by construction.
Alternative of filtering the supervisor's message was
rejected: building from source facts guarantees nothing
leaks.

### D5: One lens per reviewer, prompt carries the lens

Each reviewer prompt gets exactly one lens instruction:
Evidence ("facts support? cause or symptom?") or Process
("declarative source? PR? already handled? owner?
in-flight?"). Two reviewers, two lenses. Alternative of
one reviewer with both lenses was rejected: the issue
requires isolation so disagreement is not correlated.

### D6: Reviewer output is JSON with strict schema

Each reviewer MUST return `{"choice": "...", "reason":
"...", "evidence": ["..."]}`. The hub validates JSON,
choice in options, reason non-empty <=500, evidence array.
Invalid becomes a failed reviewer. Alternative of free text
was rejected: verdict needs a machine choice.

### D7: Verdict in code, one-line escalation

`verdict` checks: all reviewers valid and same choice ->
`agreed`; else `escalate` with one line like
`evidence: disagreed (facts show infra, not PR code)`.
The hub sanitizes that line (strip newlines and control
characters, redact secret-shaped values, truncate to the
ceiling). `agreed` maps to the apply path only for a
delegable kind while act mode is enabled; otherwise the
case waits for the owner. The verdict persists as an
additive, optional `council_verdict` field (see
Migration Plan). Timeout is a failed reviewer with
reason `timeout`. Alternative of letting a model
summarize disagreement was rejected: the issue says
"computed in code".

### D8: Fixtures under dispatch testdata

Two JSON fixtures checked in:
- `wrong_fix_same_name.json` — fix PR name equals check,
  diff unrelated.
- `threshold_as_fix.json` — proposal is a threshold bump
  presented as fix.

Tests load them and assert a dissent path. Alternative of
generating fixtures at test time was rejected: checked-in
fixtures make the traps visible to reviewers.

## Risks / Trade-offs

- **Extra latency** -> Mitigate: reviewers run in parallel,
  timeout 30s default, caps in config.
- **Vendor outage** -> Mitigate: fail-closed escalate;
  retry is the next case refresh, not a loop.
- **Lens prompt leakage** -> Mitigate: unit test asserts
  blinded prompt does not contain supervisor choice or
  reasoning substring.
- **Config drift** (reviewer model == supervisor vendor)
  -> Mitigate: load warning + runtime check both enforce
  diversity.
- **Two traps feel narrow** -> Mitigate: fixtures are
  examples; FR-003/FR-004 wording lets future traps add
  cases without spec change.

## Migration Plan

1. Ship with `supervisor.council` empty: no behavior change
   (FR-001 short-circuits to escalate, but no delegable
   kind yet triggers council).
2. Add reviewers in personal config; hub starts convening
   for the first delegable kind the epic enables.
3. Rollback: remove `[[supervisor.council.reviewers]]`
   tables or set `min_reviewers` higher than configured
   count — proposal path falls back to owner-only.
4. No DB migration; `cases.json` gains optional
   `council_verdict` field, old files without it still
   load.

## Open Questions

None. The remaining ambiguity is which kinds are delegable;
that allowlist lives in the epic's sibling change and this
design reads it. If that allowlist is not yet merged, the
council's hook is a no-op, which is the correct fail-closed
behavior.

