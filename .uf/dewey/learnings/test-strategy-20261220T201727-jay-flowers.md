---
tag: test-strategy
author: jay-flowers
category: decision
created_at: 2026-12-20T20:17:27Z
identity: test-strategy-20261220T201727-jay-flowers
tier: draft
as_of: "gh-hud@937168684d6b580309aa76394517de2d7d42e661"
---

A change branch that skips the spec tiers (no specs/NNN-* and no openspec/changes/<name>/ artifact) still owes Constitution IV a committed coverage-strategy artifact: strong de-facto coverage does not substitute, because the principle's ratchet needs specific per-layer targets in a reviewable plan. gh-hud's release-cut change (PR #553, branch release-cut) shipped every guardrail tested — an 8-row plan-failure table, a 6-row cut-refusal table with zero-dispatch assertions, a concurrency guard test, a real-socket wire round-trip, CLI exit-code tests, a GHHudChecks state-machine block — yet still violated Constitution IV because nothing documented the matrix. The cheap review-time fix: write the existing per-layer matrix (unit test per refusal branch, wire round-trip over the real socket, CLI exit codes, UI state machine, and which CI gate enforces each layer) into a committed artifact referenced from the PR. PR-body or issue prose is not a plan: it does not survive as a reviewable baseline and cannot act as a coverage ratchet for the next change to the same files.
