---
tag: testing
author: jay-flowers
category: context
created_at: 2026-12-26T17:50:07Z
identity: testing-20261226T175007-jay-flowers
tier: draft
as_of: "gh-hud@ed11b34ce7a4af07c71da659de2cc7c81deb169e"
---

gh-hud's review council (the divisor-gaze-testing persona) treats a regression test that asserts the exact error string — including OS-specific text like "stat <path>: no such file or directory" — as satisfying AGENTS.md's "assert the exact result" rule, because the string is deterministic on the Linux CI matrix where the tests run. It surfaces the OS-text coupling as a LOW advisory, never a blocker, and notes errors.Is(err, os.ErrNotExist) plus a path check as the more portable alternative if a Windows leg ever joins the matrix. The exact-string assertion is the house style; the accepted proof the test covers the branch is the mutation check — delete the guard and watch the test fail with the old opaque message.
