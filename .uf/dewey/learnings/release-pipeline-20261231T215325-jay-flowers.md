---
tag: release-pipeline
author: jay-flowers
category: gotcha
created_at: 2026-12-31T21:53:25Z
identity: release-pipeline-20261231T215325-jay-flowers
tier: draft
as_of: "gh-hud@9817cc154013df8688fb5b68cbb43981ca92c217"
evidence:
  - ".github/workflows/ci.yml"
  - ".github/workflows/mac.yml"
  - ".github/workflows/android.yml"
  - "dewey:.uf/artifacts/dispatch/5c14a7a0-8b10-4d45-8a92-a4d089ac28ef.json"
supersedes: "release-pipeline-20261231T214828-jay-flowers"
---

gh-hud's proto-companion checks (make proto-breaking, make mac-check, make android) live outside `make ci`, so a Go-focused local soft gate on a proto-changing diff is incomplete evidence — run the three targets or state which host blocked each (mac-check needs macOS). But they do NOT live outside CI: ci.yml runs make proto-breaking against a base fetched into the runner (BREAKING_AGAINST="$RUNNER_TEMP/base"), mac.yml runs make mac-check, and android.yml builds via gradle — all triggered on pull_request. The round-3 review advisory's "nothing between now and merge compiles the regenerated Mac and Android clients" came from reading ci.yml's job list alone; the real gap is local evidence only, and CI's proto-breaking compares against a run-time-fetched base, so a stale fork's phantom deletions (main gaining fields after the branch's merge-base) resolve once the merge ref restores them.
