---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-20T03:21:05Z
identity: test-quality-20261220T032105-jay-flowers
tier: draft
as_of: "gh-hud@993b31a061e750bb2dc82d0da259ece08fc1f7a4"
---

When a new status/state value ships to gh-hud's clients, every consumer's guard must gain a row in the same change — and "consumer" includes the macOS check harness (macos/Sources/GHHudChecks, run by `make mac-check` and the mac.yml workflow) and the shared cross-client fixtures under testdata/clients/, not just Go *_test.go files and Android's DeweyTest. Swift's string switch over state names carries a default arm, so the compiler gives no exhaustiveness protection: dropping a case silently falls to the default tone (.warn, the unreachable/skipped look). The fleet-ansible change (gh-hud#530) added tone("patching") rows to Android's DeweyTest and the Go consumers (internal/ui/fleet_test.go, cmd/gh-hud/rollout_test.go), but left GHHudChecks' FleetList.tone guard (main.swift:837 already checks "reindexing") and the dashboard.json fleet fixture unextended, so the new Swift case shipped unexecuted — the PR #356 pattern (learning/test-quality-20261216T142940) repeating on a non-Go client. The cheap discipline: for each new state value, grep every client for its tone/state switch and add the one-line check next to the existing guard, or put the new state into the shared fixture and regenerate with `make client-fixtures` so all clients and the golden .views.txt renders cover it at once.
