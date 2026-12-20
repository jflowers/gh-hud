---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-20T21:45:47Z
identity: test-coverage-20261220T214547-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

gh-hud's dispatch clip() (supervisor_run.go) truncates bytes (`len(s) > n`, `s[:n-1] + "…"`), while the same package counts characters with utf8.RuneCountInString elsewhere (supervisor_action.go, supervisor_execute.go) and internal/api's audit clip backs off to a rune boundary under a utf8.ValidString test guard (audit.go:208, audit_test.go:148). PR #598's clipped() regression tests pinned the ASCII path only: a rune-count==200 assertion with a "200 characters" doc holds for ASCII input but diverges for multi-byte error text, where clip splits a rune and comment-history.json silently stores U+FFFD. A clipping regression test needs a multi-byte row asserting utf8.ValidString plus the bound — the audit_test.go:148 pattern — or the byte semantics stays unpinned behind character-shaped prose.
