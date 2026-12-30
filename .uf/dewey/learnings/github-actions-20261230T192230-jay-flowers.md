---
tag: github-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-30T19:22:30Z
identity: github-actions-20261230T192230-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - ".uf/artifacts/dispatch/bba1ce0f-d9cd-425e-ab48-43efdb95072d.json"
  - ".github/workflows/ci.yml"
  - "session:ses_d38684cd8ffeWsScmJou18zF21"
---

In a `bash -eo pipefail` GitHub Actions step (the default when no `shell:` key is set), `gh api -i` on a 404 exits 1 while still printing the HTTP status line to stdout, so a bare assignment `flag="$(gh api -i ... | head -n 1)"` aborts the script before any case can read the 404 as a value. Assign with `|| true` and match the first status line against explicit patterns (*" 200"*, *" 404"*), failing closed on anything else — an unreadable flag leaves the variable empty and the catch-all arm fails the gate. Proven across six scenarios in gh-hud's ci-ok advisory-to-required v2 gate (gh-hud#1104); the defect was latent until the first v2 leg failure, exactly the state the advisory existed for.
