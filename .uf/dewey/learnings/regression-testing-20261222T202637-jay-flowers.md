---
tag: regression-testing
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:26:37Z
identity: regression-testing-20261222T202637-jay-flowers
tier: draft
as_of: "gh-hud@1754dcd767e6fb03345767490e1f5ae37646a1b5"
---

A wiring fix is not pinned by a test of the newly added function. gh-hud PR #710 shows the trap: TestToolkitNotifyIsAnAlert exercised hub.ToolkitNotify in isolation, but the fix's real change was the composition line (buildToolkit's `Notify: notifyFn`), and reverting that line left the entire suite green, re-introducing the bug it closed. When a bug fix's essence is routing component X through component Y, write the regression test at the composition layer: assemble the real components exactly as production does (the builder function or the same closure shape), inject only the execution seam (a fake command runner), drive one notify-worthy transition, and assert the end-to-end observable effect (event kind, alert type, mute behavior). Gauge the pin by mentally reverting the wiring line — if no test fails, the regression test does not exist yet.
