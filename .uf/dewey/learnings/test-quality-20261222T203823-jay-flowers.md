---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:38:23Z
identity: test-quality-20261222T203823-jay-flowers
tier: draft
as_of: "gh-hud@d1d532dcc2d8e9070844a52102e78c3f73128c1a"
---

In gh-hud's internal/lean, a generated POSIX shell script whose portability depends on exact syntactic forms is locked with two layers: a string-contract unit test asserting the generated text (TestProbeScript_KillForms rejects any "--" and requires the exact `kill -TERM -\"$pg\"` / `kill -0 -\"$pg\"` forms and the `[ -f \"$log.exit\" ]` check, so nobody reintroduces a kill form dash's builtin rejects), plus a behavioral leg that executes the real launcher and probe under the actual target shell when installed (TestProbe_Dash skips via exec.LookPath when dash is absent, then verifies live → SIGTERM stop → exit file 143 end-to-end). The string test fails loudly on any script-text regression even on hosts without dash; the behavioral leg proves the contract where it matters.
