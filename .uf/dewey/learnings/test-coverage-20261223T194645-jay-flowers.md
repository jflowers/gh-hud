---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:46:45Z
identity: test-coverage-20261223T194645-jay-flowers
tier: draft
as_of: "gh-hud@cb2582556a40a3863703816c83735ce9c78f0769"
---

RunUsage's nil/zero distinction (gh-hud PR #770, feeding the #626 ripwire trial) is measurement contract, not representation detail: nil means unmeasured (not yet read, lean run, unreadable session — hub.proto: "unset until read, and for lean runs"), while a zeroed struct means a measured run that spent nothing. A nil-inversion in runUsageFromPB or a dropped nil guard in runUsageToPB (internal/api/convert.go) turns every unmeasured run into an apparent zero-cost run, silently biasing the A/B arm comparison — arms differ in lean-run and subagent-delegation rates by design, so the bias differs per arm — while the suite stays green, because the convert_test.go reflection filler always allocs pointers and only a TestZeroValuesStayZero nil-stays-nil assertion (the file's ReviewAsk precedent at convert_test.go:198-213) can catch it. When a wire field feeds a decision rule (a trial's arm comparison), its absence semantics need the same explicit deletion-blocking pin as its values.
