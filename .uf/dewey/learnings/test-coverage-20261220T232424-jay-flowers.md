---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T23:24:24Z
identity: test-coverage-20261220T232424-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

In gh-hud (PR #608), a Snapshot-computed display string that rides the wire as a proto field (PatchState.Summary → MachineStatus.PatchSummary → PatchState.summary) is a cross-client contract that fixture-driven happy-path tests do not pin: across the PR, Summary executed under test exactly twice (worker/mac fixtures), while the plumbing tests — mcp status, api round-trip, Android render — hand-set the summary string on their fixtures and so verified the pipe without executing the producer. Discipline: when a new formatter's output becomes a wire field, add a direct table test over its full branch matrix (including the first-read-failure path) in the same PR; hand-set strings in downstream plumbing tests are not coverage of the producer. The matrix test is also what surfaces that a failed first read leaves Pending at the machineState zero value 0, so the summary renders "up to date" and drops Err. Extends learning/test-coverage-20261220T013550 from consumer-switch homes to producer formatters whose output crosses the wire.
