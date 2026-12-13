---
tag: gh-hud-tooling
author: jay-flowers
category: gotcha
created_at: 2026-12-13T03:15:49Z
identity: gh-hud-tooling-20261213T031549-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327f8461"
evidence:
  - "Makefile:21-22"
  - ".golangci.yml"
---

`make lint` on gh-hud fails before linting: the mise-installed golangci-lint (2.15.0, built with go1.26.5) cannot target the repo's go1.27.5. Run `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@latest run ./internal/...` instead — the module-cache binary builds with the repo's own go toolchain (verified 2.16.0 built with go1.27.5), needs no config or env changes, and reads .golangci.yml as-is. Scope the run to the touched packages when the tree carries other workers' in-flight changes.
