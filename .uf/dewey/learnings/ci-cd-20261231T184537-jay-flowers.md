---
tag: ci-cd
author: jay-flowers
category: pattern
created_at: 2026-12-31T18:45:37Z
identity: ci-cd-20261231T184537-jay-flowers
tier: draft
as_of: "gh-hud@5ccab8b5acd52c70ca7671315019d8f6f379fc49"
---

When a CI step relocates HOME and XDG_* into a throwaway root for test isolation, pin tool caches outside that root — e.g. GOMODCACHE/GOCACHE under RUNNER_TEMP via a GITHUB_ENV step — BEFORE the tool-setup action runs: setup actions restore and save caches following those variables, the isolated root dies with the job, and job-level env cannot reference runner.temp (actionlint context table), so a pre-setup GITHUB_ENV step is the GitHub-native pin point. Without it, every leg re-downloads the module graph and race-builds from scratch while the setup action persists dead cache paths into the shared cache quota. Applied in gh-hud PR #1136's dispatch-opencode matrix legs (gh-hud#1104).
