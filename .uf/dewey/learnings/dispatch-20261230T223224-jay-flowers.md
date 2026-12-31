---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-30T22:32:24Z
identity: dispatch-20261230T223224-jay-flowers
tier: draft
as_of: "gh-hud@736114aea02a0d5c89768b058cbafb758c144aec"
evidence:
  - ".uf/artifacts/dispatch/941a300f-9986-4670-b395-ea56df677f90.json"
  - "internal/dispatch/v2finish.go"
  - "internal/dispatch/finish.go"
---

In a fail-closed liveness gate, every read that can fail must be classified as unreadable — not only the calls that return an error. The v2 subagent gate in internal/dispatch/v2finish.go swallowed sessionIDFor's lookupMiss return, so a failed session listing collapsed into "no session" and reaped the run immediately instead of holding it to the orphan bound, while the same function's error-returning liveness read held correctly; the gate thus failed open on exactly the leg its orphan bound was built for. When a helper returns (value, missReason), treat an empty value WITH a miss reason as unreadable (hold to the bound), and only an empty value with an empty miss reason as a genuine no-result (terminal). Also pin the distinction in tests: a fixture that always supplies the value leaves the miss leg untested.
