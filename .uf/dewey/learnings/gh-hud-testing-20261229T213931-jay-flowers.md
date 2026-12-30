---
tag: gh-hud-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-29T21:39:31Z
identity: gh-hud-testing-20261229T213931-jay-flowers
tier: draft
as_of: "gh-hud@3ac7fc5c"
evidence:
  - "gh-hud:internal/api/client_release_deadline_test.go:131"
  - "session:saw it fail identically on a clean main worktree"
---

In gh-hud, TestReleasePlanDeadline_CallerDeadlineWins (internal/api/client_release_deadline_test.go) is a pre-existing wall-clock timing flake: it asserts elapsed >= a scaled 30ms caller deadline and fails under full-package load when the timer fires at ~29.7ms. It reproduces on a clean checkout of main (verified via git worktree 2026-12-29) and passes standalone with -count=3. A full `go test ./internal/api` failure naming only this test is not a regression from your change — verify against main before chasing it. It is exactly the timing-dependence AGENTS.md warns about.
