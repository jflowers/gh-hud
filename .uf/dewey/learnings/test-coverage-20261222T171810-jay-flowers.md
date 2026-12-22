---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T17:18:10Z
identity: test-coverage-20261222T171810-jay-flowers
tier: draft
as_of: "gh-hud@d17a46789d780b22c12fcc9d3f23f18b1f488e77"
---

In gh-hud, a config feature whose meaning is an explicit zero (max_concurrent = 0 → the hub takes no dispatch) survives a normalize boundary only via a companion boolean (dispatch.Options.NoHubSlots), because the int field's zero value means "unset" and normalizeOptions would clamp it back to the default 2. That boolean's single production assignment — dispatchOptionsWith in cmd/gh-hud/main.go, which both the initial build and every hub reload go through (hub.Options.DispatchOptions → internal/hub/config.go SetOptions) — is the feature's one deletable line: helper-level tests that hand-set the flag (normalizeOptions) or hand-build Machine{Max: 0} (pickMachines, slotFree) stay green without it. Pin the assignment at the boundary with the existing dispatchOptions test pattern (cmd/gh-hud/labels_test.go TestDispatchOptionsCarryLabelRules), pin the Options→Machine glue (localMachine().Max) at the Dispatcher level via New(), and drive the aimed-dispatch refusal through DispatchIn rather than slotFree — extending the slotFree/dispatchCore wiring rule (learning/test-coverage-20261217T161008) from concurrency fixes to flag-carrying config features.
