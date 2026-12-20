---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T04:02:50Z
identity: test-coverage-20261220T040250-jay-flowers
tier: draft
as_of: "gh-hud@13ce5fdcdc3b5303faacf7d5022d71b3cf10ef9b"
---

In gh-hud, threading a fleet State value into client display switches is a sweep across every client's established check home — including non-Go, non-test-framework homes. PR #530's fix revision extended the Go homes (Busy, SetMachines, Dewey-pass refusal, internal/ui fleet rows, the cmd rollout fake) and Android (DeweyTest tone assertion) but missed two: macOS FleetList.tone gained "patching" (Fleet.swift:92) with no row beside GHHudChecks/main.swift:837's tone("reindexing") check — a check *target*, not a *_test file — and the coordinator's Snapshot Active switch (fleet.go:871) kept its draining-only home while its sibling Busy got a direct-set loop in the same revision. Discipline: after a state threads into N clients, grep each client source tree for the sibling state strings ("applying", "reindexing") and extend every hit's home in the same change; homes living in executable check suites (GHHudChecks) don't match *_test globs, so grep the source trees, not the test directories. Extends learning/test-coverage-20261220T013550 from Go test homes to all client check homes.
