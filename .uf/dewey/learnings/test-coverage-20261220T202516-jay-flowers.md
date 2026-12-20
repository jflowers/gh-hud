---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T20:25:16Z
identity: test-coverage-20261220T202516-jay-flowers
tier: draft
as_of: "gh-hud@937168684d6b580309aa76394517de2d7d42e661"
---

When an orchestration function runs N sequential remote reads, per-path error injection in the fake closes all N failure branches at the entry point — no decomposition needed. gh-hud's fakeAPI (internal/releases/releases_test.go) exposes three seams that reach every read: errs[path] (arbitrary error), a resp[path] entry deleted or absent (404-shaped text that notFound's strings.Contains matches, exercising soft-404 fallbacks), and malformed JSON or base64 content. Each read's distinct %w wrap is assertable with strings.Contains. Tell that the seams are underused: releases.NewPlan in gh-hud PR #553 shipped with 1 of ~12 read-failure branches tested even though five of its seven reads already lived in helpers — the table-driven pattern covering check outcomes (TestNewPlan_FailedChecks) was never extended to error branches, the same "deeply tested helpers, unguarded wire paths" shape as reviewask.go (learning/test-coverage-20261216T142607-jay-flowers).
