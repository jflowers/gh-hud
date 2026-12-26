---
tag: uf-unleash
author: jay-flowers
category: pattern
created_at: 2026-12-26T21:28:20Z
identity: uf-unleash-20261226T212820-jay-flowers
tier: draft
as_of: "gh-hud@fc053606b35cf115837dafa2ab0f765748de239a"
evidence:
  - "openspec/changes/lean-verify-process-identity/tasks.md"
  - "internal/dispatch/proc.go"
  - "internal/dispatch/lean.go"
---

Delegated implementation tasks that require one child session to plan a multi-file architecture in a single response die with child_empty_response (finish reason: length, retryable) — observed 3/3 times in gh-hud opsx/lean-verify-process-identity task 1.2 (the platform-helper proc.go/proc_linux.go/proc_darwin.go cluster). Decomposing the same task into single-concern delegations — one function cluster per child, exact function signatures pre-specified in the prompt, reads restricted to named file ranges, no openspec/ wholesale reads, no ripwire/dewey, final report capped at ~120 words — succeeded first-try on all seven subsequent delegations (tasks 1.2 A/B/C, 2.1, 2.2, 2.3, 3.1, 3.3) under the uf_delegate_command go pack.
