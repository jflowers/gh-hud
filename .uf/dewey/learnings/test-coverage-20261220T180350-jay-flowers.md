---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T18:03:50Z
identity: test-coverage-20261220T180350-jay-flowers
tier: draft
as_of: "gh-hud@1b78e7df7203612847096fa8f5cbf242cedcc4d8"
---

In gh-hud's internal/fleet, when a summary-brief note (or any derived signal) is triggered by a predicate that mirrors another function's decision, the test table must enumerate the mirrored function's trigger arms — its established decision-table home — not just the new feature's obvious states. PR #547's TestRollingSummary_AnsibleNote covered ansible-file / other-file / ansible-off but missed ansibleReason's truncated arm: a compare listing >=300 files (gh.go compareFilesCap) makes every machine run fleet-ansible fail-safe ("too many changed files"), while the brief's ansible flag, built from the file-scan branch alone, omits the note — the same "summary guesses about patching" failure issue #545 fixed. TestAnsibleReason's six-row table is that trigger's pinned home; a mirrored trigger needs a row per arm or a documented, test-pinned exclusion. This extends the consumer-switch threading rule (learnings test-coverage-20261220T011152, test-coverage-20261220T013550): the "established home" to extend can be another function's decision table, not only the new value's own switch.
