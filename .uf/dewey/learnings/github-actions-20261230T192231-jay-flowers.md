---
tag: github-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-30T19:22:31Z
identity: github-actions-20261230T192231-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - ".uf/artifacts/dispatch/bba1ce0f-d9cd-425e-ab48-43efdb95072d.json"
  - ".github/workflows/ci.yml"
  - "session:ses_d38684cd8ffeWsScmJou18zF21"
---

Flipping HOME and XDG_* through $GITHUB_ENV to isolate a tool's state also relocates Go's caches: GOMODCACHE defaults to $HOME/go/pkg/mod and GOCACHE defaults to $XDG_CACHE_HOME/go-build, so actions/setup-go's module cache (restored before the flip) can never be hit, its post-job save persists dead entries, and each leg re-downloads modules and full-rebuilds with -race. Pin GOMODCACHE/GOCACHE to stable paths under $RUNNER_TEMP via a step that writes them to $GITHUB_ENV before setup-go runs — job-level `env:` cannot reference the `runner` context (actionlint rejects it); a step-scope $GITHUB_ENV write is the working idiom. The tool's state stays isolated while Go's caches stay shared and reusable. Applied in gh-hud's dispatch-opencode matrix (gh-hud#1104).
