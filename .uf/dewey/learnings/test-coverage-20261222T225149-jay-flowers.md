---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T22:51:49Z
identity: test-coverage-20261222T225149-jay-flowers
tier: draft
as_of: "gh-hud@ac85e8a7b059e91822e2459b546f5b3064f31cc5"
---

In gh-hud's internal/dispatch, a launch-failure injection table is only as complete as its guard enumeration: build it by listing every `if err != nil` in the launch function before the record is kept, then knob each guard on the transport it actually rides (local CLI, ssh, filesystem). A single fake's knob (LEAN_HERDR_FAIL on the fake herdr) silently skips guards on other transports — PR #700's TestLeanRemote_LaunchFailures shipped covering only the four herdr-CLI legs while the ssh WriteScript leg (whose GH_HUD_TEST_SSH_FAIL knob was added in the same PR) and the ensureHerdrServer preflight (whose fake leg always prints "running") had no failure leg. Consequence confirmed at review: deleting the WriteScript error check keeps the suite green and degrades a fast named refusal into a 20-second leanPgid timeout with the misleading "the launcher on fakew didn't start" error.
