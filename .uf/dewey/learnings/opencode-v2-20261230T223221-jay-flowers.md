---
tag: opencode-v2
author: jay-flowers
category: gotcha
created_at: 2026-12-30T22:32:21Z
identity: opencode-v2-20261230T223221-jay-flowers
tier: draft
as_of: "gh-hud@736114aea02a0d5c89768b058cbafb758c144aec"
evidence:
  - ".uf/artifacts/dispatch/63c8dddb-f054-4c34-ac32-274d8b3a7a5c.json"
  - "internal/dispatch/v2finish.go"
  - "internal/dispatch/v2api_linux_test.go"
  - "internal/dispatch/dispatch.go"
superseded_by: "opencode-v2-20261231T030248-jay-flowers"
validity: "superseded"
---

In gh-hud's dispatch, every hub-side opencode v2 CLI invocation must be measured against the pinned binary before it ships: without the --standalone prefix a v2 CLI waits on the background service a dispatch machine never runs and never returns (measured for `session list` and `session export` in the start-and-confine-agents-on-opencode-v2 change, dispatch.go sessionListOut / tui.go exportSession). The change's own FR-008 gate (v2finish.go v2SessionLiveness, v2InterruptSession) shipped `opencode api` calls without the flag and with no live-binary test, so the gate's argv was unverified even though the whole change exists to verify v2 behavior against the pinned binary. Pin each new v2 CLI argv shape with a live-binary test the way the probe, refusal, and TUI attach tests pin theirs.
