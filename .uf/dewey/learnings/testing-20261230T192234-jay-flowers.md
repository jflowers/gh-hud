---
tag: testing
author: jay-flowers
category: gotcha
created_at: 2026-12-30T19:22:34Z
identity: testing-20261230T192234-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - "internal/dispatch/testutil/xdg.go"
  - "internal/dispatch/testutil/xdg_test.go"
  - ".uf/artifacts/dispatch/bba1ce0f-d9cd-425e-ab48-43efdb95072d.json"
  - "session:ses_d38684cd8ffeWsScmJou18zF21"
---

testutil.IsolatedXDG mutates the process environment via os.Setenv rather than t.Setenv, so — unlike t.Setenv — it does not panic when the test also calls t.Parallel. Its no-parallel contract is enforced only by a doc comment; a future test combining IsolatedXDG with t.Parallel races on the global environment. Tests using it must stay non-parallel, the same restriction t.Setenv enforces mechanically. Flagged by divisor-sre reviewing gh-hud#1104.
