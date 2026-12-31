---
tag: release-pipeline
author: jay-flowers
category: gotcha
created_at: 2026-12-31T21:48:28Z
identity: release-pipeline-20261231T214828-jay-flowers
tier: draft
as_of: "gh-hud@9817cc154013df8688fb5b68cbb43981ca92c217"
evidence:
  - "dewey:.uf/artifacts/dispatch/5c14a7a0-8b10-4d45-8a92-a4d089ac28ef.json"
  - "Makefile"
  - ".github/workflows/ci.yml"
superseded_by: "release-pipeline-20261231T215325-jay-flowers"
validity: "superseded"
---

In gh-hud, the Go-side soft gate (make tidy, proto-check, lint, race tests, coverage floor, govulncheck, smoke build) can pass 7/7 on a proto-changing diff while omitting the three checks AGENTS.md attaches to proto/ edits — make proto-breaking, make mac-check, make android — because they live outside make ci and nothing at PR time runs them (ci.yml gates Go, Gaze and vibe-check only). A diff that regenerates Swift/Java/Kotlin clients therefore reaches review with its declared client platforms uncompiled. Reviewers should treat "diff touches proto/ plus a pre-flight that lists only Go checks" as an automatic release-pipeline gap, independent of how routine the generated code looks; the review evidence should either run the three targets or state which host blocked them (mac-check needs macOS).
