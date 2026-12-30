---
tag: opencode
author: jay-flowers
category: gotcha
created_at: 2026-12-30T19:22:33Z
identity: opencode-20261230T192233-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - "internal/dispatch/testutil/port.go"
  - "internal/dispatch/herdr_permission_test.go"
  - ".uf/artifacts/dispatch/bba1ce0f-d9cd-425e-ab48-43efdb95072d.json"
  - "session:ses_d38684cd8ffeWsScmJou18zF21"
---

opencode v2 (2.6.7) `session list` and `session export` talk to a machine-global managed service bound to a fixed port (49374 on the default channel) even under isolated XDG roots, so isolated tests still contend with each other and with a developer's live service; run them `--standalone` to get a private server on an ephemeral port that dies with the command. v1 (1.14.x) has no service at all and its top-level `export <id>` argv differs from v2's `session export <id>`. opencode exposes no port env var — port injection is a `--port=<n>` argv token. Both majors read PWD as the project dir, so spawned children need PWD pinned to the checkout.
