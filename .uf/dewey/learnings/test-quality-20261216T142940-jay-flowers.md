---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:29:40Z
identity: test-quality-20261216T142940-jay-flowers
tier: draft
as_of: "gh-hud@341101aaa97004d326502130cd2e4e703479a62b"
---

When adding a value to a status enum (like gh-hud's new RunSuperseded), grep every consumer of the status set and extend each consumer's test in the same change — not just the core-state tests. In gh-hud PR #356 the core transitions (runStatus table, cancel, merge-hold) got new test rows, but five presentation consumers that already had table-driven guards (hub alerts finishedText, TUI run detail words, agents tab, row attention slot, and both mobile clients' RunTag maps plus GHHudChecks) were left untouched, so each new switch branch shipped unverified; the agents-tab gap even hid a live truncation defect (shortStatus returns \"superseded\" at 10 columns into a 9-column padPlain cell, rendering \"supersede…\"). The cheap discipline: for each `case NewStatus:` added, add a row/case to the test that guards that switch — the existing tables make it a one-line fix each.
