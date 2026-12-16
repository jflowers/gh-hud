---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:07:05Z
identity: test-coverage-20261216T140705-jay-flowers
tier: draft
as_of: "gh-hud@48cda683e9c7557de6f0eada33a7fdd28b4d281c"
evidence:
  - ".uf/artifacts/dispatch/335954fe-4bb8-4032-b957-3e2147d00d2f.json"
---

In gh-hud, threading a new RunStatus through the codebase is a sweep across consumer test matrices, not just adding the status constant: every surface that switches on status has an established test home that must gain a row for the new value — TestRunStatus (finish_test.go, runStatus derivation), TestRunsTextVariants (alerts_test.go, notification text), TestRunViewFitsAndShowsDetail / TestAgentsTabShowsRunDetail (run detail and Agents tab rendering), TestRunHold / TestMootRunHold (automerge holds). CI runs go test -coverprofile but enforces no coverage threshold, so an unextended matrix stays green while the new branch renders unpinned; a mutant that drops the new status from any switch survives the suite. Verify each consumer switch before declaring the threading done: some are safe by construction (coord.go's stage switch is guarded by last.Moot == ""; isRound keys on Moot, not Status; fullsend records never carry Moot), and those need no new rows.
