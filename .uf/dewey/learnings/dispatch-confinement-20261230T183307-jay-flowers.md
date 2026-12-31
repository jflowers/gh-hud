---
tag: dispatch-confinement
author: jay-flowers
category: gotcha
created_at: 2026-12-30T18:33:07Z
identity: dispatch-confinement-20261230T183307-jay-flowers
tier: draft
as_of: "gh-hud@736114aea02a0d5c89768b058cbafb758c144aec"
evidence:
  - "dewey:internal/dispatch/herdr.go:322"
  - "dewey:internal/dispatch/herdr.go:341"
  - "dewey:internal/dispatch/v2policy.go:534"
  - "dewey:internal/dispatch/v2probe.go:61"
  - "session:dispatch-correlation-7911ef1c-5eba-4d76-958c-72f817dc2104"
---

A refusal marker that a wait-output regex matches but no production line emits is dead signal: in the v2 confinement work, '-noconfine' was parsed (herdr.go wait-output regex) and mapped to a refusal, but the v2PaneSetup fragment that prints it was never wired into the production pane path — so the in-pane verification could never fire while every direct-unit test stayed green, and remote machines dispatched with no gate. When reviewing a new refusal or readiness signal, grep for its emitter, not just its handler, and require one test that drives the signal through the real production call path rather than calling the builder directly.
