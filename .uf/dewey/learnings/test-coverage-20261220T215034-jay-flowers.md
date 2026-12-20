---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T21:50:34Z
identity: test-coverage-20261220T215034-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud, a coverage-strategy artifact's cover-or-accept inventory must be derived by enumerating every new command surface the diff adds — HubConnection methods, PlanCommands functions, menu day-value mappings, view-to-CutTarget construction — and checking each against the declared gate, because hand-curating the inventory around model-level pins (CutPlan, CaseRow) leaves the wiring both unpinned and unlisted. PR #553's coverage.md inventories convert/hub/findRun/printPlan gaps but omits HubConnection.snoozeRelease/releasePlan/cutRelease, PlanCommands.snooze's 1/7/0 day mapping, and the PlanPane/ReleasesPane CutTarget wiring — none of which GHHudChecks pins, even though its live section pins comparable commands (unqueue, moveQueued, enrollEpic), so a swapped day value or mis-wired request keeps the macOS gate green. Tell: after writing the inventory, walk the diff's HubConnection and commands hunks and ask "which check fails if this line swaps a value or mis-wires a request?" — if no check fails, the line belongs in the inventory. Extends learning/test-coverage-20261220T204221's per-surface pinning rule from the checks target to the coverage artifact itself.
