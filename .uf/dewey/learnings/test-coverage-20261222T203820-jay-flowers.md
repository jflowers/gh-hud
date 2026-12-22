---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:38:20Z
identity: test-coverage-20261222T203820-jay-flowers
tier: draft
as_of: "gh-hud@d1d532dcc2d8e9070844a52102e78c3f73128c1a"
---

In gh-hud's internal/dispatch, a failure-injection table for a new launch sequence must cover every transport the sequence uses, not only the primary one. The feat/lean-remote branch's TestLeanRemote_LaunchFailures gave the fake herdr a LEAN_HERDR_FAIL knob for its workspace/tab/wait/run legs but left the herdr preflight guard (ensureHerdrServer → "status server") without a knob (the fake leg always prints "running") and left the first ssh command (WriteScript, "write the launcher on %s") without a table leg — even though the GH_HUD_TEST_SSH_FAIL knob added to fakeSSH isolates exactly that leg, because ensureHerdrServer goes through the local herdr CLI, not ssh, so ssh-down hits WriteScript first. Without those two legs, dropping the WriteScript error check stays green and degrades a fast named refusal into a 20-second leanPgid timeout with a misleading error. Rule: enumerate every `if err != nil` before the record is kept in the function under test, map each to a knob and a table leg, and check which transport (CLI, ssh, filesystem) each guard rides so the knob lands on the intended leg.
