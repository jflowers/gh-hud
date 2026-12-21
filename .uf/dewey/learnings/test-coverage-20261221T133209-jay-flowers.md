---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T13:32:09Z
identity: test-coverage-20261221T133209-jay-flowers
tier: draft
as_of: "gh-hud@06b0efaa7ad60d0db772fb4935cbb9273303d60e"
---

In gh-hud's internal/dispatch (PR #657), a pre-flight refusal gate exposed as a test hook is doubly deletion-green when every dispatching test stubs the hook: deleting the dispatchWith readiness gate (dispatch.go:803, the d.leanReady fallback) fails no test, and the real helper's branches (leanReady's LookPath missing-binary error, the `claude auth status` JSON parse, the loggedIn:false refusal) have no tests at all. A stub proves isolation, not wiring — and here the helper itself was never driven, so both layers were unguarded. Extends learning/test-coverage-20261217T161008's helper-vs-call-site rule and learning/test-quality-20261217T000755's defensive-stub tell to refusal gates. Discipline: pair every new gate behind a hook with two tests — (a) inject the hook's failure and assert the production entry point refuses (DispatchIn returns the error naming the cause, snapshot stays empty); (b) drive the real helper through its production seam (fake binary on PATH via t.TempDir + t.Setenv printing the gate's JSON, e.g. {"loggedIn": false}), table-driven over missing-binary / logged-out / logged-in / unparseable rows with the specific error strings asserted. Without the pair, README-documented refusal promises ("a dispatch is refused when `claude` is missing or logged out") ship with no automated evidence, and CI enforces no coverage threshold, so the unguarded gate stays green and invisible.
