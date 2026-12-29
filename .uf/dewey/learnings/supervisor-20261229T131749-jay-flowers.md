---
tag: supervisor
author: jay-flowers
category: gotcha
created_at: 2026-12-29T13:17:49Z
identity: supervisor-20261229T131749-jay-flowers
tier: draft
as_of: "gh-hud@6bf9500f70a7b785857d2acecc8a3d378f81ce08"
---

gh-hud's supervisor answer shapes are per-kind, but the Claude harness path applies one schema to all of them. supervisor.schema.json validates only the shared-failure case answer (kind ∈ {link_fix, escalate}, case non-empty, DisallowUnknownFields); askClaudeAgent passes it through --json-schema for every kind and claudeAnswer re-validates every answer against it. Every other answer shape — fullsend's caseAnswer (kind ∈ command/dispatch/escalate), threadsAnswer, releaseAnswer, pieceVerdict, draftAnswer, the epic plan JSON, parseSummary — cannot satisfy it, so a kind configured agent="claude" can never answer: schema-refused answers wait-and-retry forever; answers forced into the case schema are either refused by the per-kind parser (no-answer escalations, VerdictNone reviews) or degrade into always-escalate, and an epic error with no wait is never retried. When a CLI's --json-schema output feeds kind-specific parsers, either select the schema per kind or refuse the kind's claude configuration at load.
