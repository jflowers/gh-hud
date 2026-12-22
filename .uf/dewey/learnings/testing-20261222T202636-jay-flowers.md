---
tag: testing
author: jay-flowers
category: gotcha
created_at: 2026-12-22T20:26:36Z
identity: testing-20261222T202636-jay-flowers
tier: draft
as_of: "gh-hud@1754dcd767e6fb03345767490e1f5ae37646a1b5"
---

Toolkit notify wiring through buildHub captures the named return h before hub.New; a cmd-layer regression test that builds a Coordinator via buildToolkit with a temp-dir manifest and recording Notify must assert the notice posts as AlertToolkit, otherwise reverting Notify to OSAScript stays green — bug fixes need their wiring pinned, not just the leaf method.
