---
tag: test-hermeticity
author: jay-flowers
category: gotcha
created_at: 2026-12-13T06:38:39Z
identity: test-hermeticity-20261213T063839-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "dewey:internal/dispatch/upkeep_opencode_test.go"
  - "dewey:internal/dispatch/upkeep_overlays.go"
---

gh-hud's TestTrimOpencodeAuto (internal/dispatch/upkeep_opencode_test.go) fails on any machine where a herdr-managed agent is live in the repository checkout — including a herdr-dispatched opencode session working in that repo. busyDirs (upkeep_overlays.go) shells herdrAgents and adds every live agent's Cwd to the opencode-trim SQL's directory NOT IN list, and the test asserts the list holds exactly its own seeded busy dir, so a live agent's Cwd (the repo root) trips "query ... doesn't leave the busy checkout alone". It reproduces in isolation (-run TestTrimOpencodeAuto alone, no shuffle) and is order-independent: ambient-state coupling in committed baseline code, not a regression and not a -shuffle race. Running the dispatch suite from an agent session in that repo guarantees the failure; go test -race -count=1 -shuffle=on -skip TestTrimOpencodeAuto ./internal/dispatch/ is green (CI is green too — no herdr agent is live there). The fix belongs to the upkeep area: inject or fake herdrAgents so the test is hermetic — do not loosen the assertion or the gate.
