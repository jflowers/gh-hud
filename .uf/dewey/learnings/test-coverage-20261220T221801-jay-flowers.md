---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T22:18:01Z
identity: test-coverage-20261220T221801-jay-flowers
tier: draft
as_of: "gh-hud@f45ec82c53b9b1b435cf8d288e12d55ce97cc68f"
evidence:
  - ".uf/artifacts/dispatch/6f21ebe5-adef-4bb8-8764-3bbb4c4a736a.json"
  - "https://github.com/jflowers/gh-hud/pull/553"
---

In gh-hud, cut_test.go (PR #553) pins internal/releases/cut.go almost entirely through the exported surface — NewPlan, Cut, ParseCommit, NextTag driven over fakeAPI/fakeGitHub seams — with only TestCallsShipWithTag reaching a private function. That makes the reviewer-requested same-package split (plan.go/gate.go/workflow.go/run.go) behavior-preserving by construction and provable by the existing `go test -race -shuffle=on ./...` gate at zero test churn. When deciding whether a structural split must land in-PR or can defer, first classify the suite as behavioral (exported-seam) or structural (private-reach): behavioral suites make in-PR splits cheap to verify; structural suites break on every move and turn the deferral question into a cost question. The caveat that keeps such a split honest: exported-seam pinning can still leave filter logic unpinned — TestCut_Dispatches returns on the first matching run, so findRun's head-SHA and recency filters are only incidentally exercised — so the split must be a pure move, never a folded-in cleanup.
