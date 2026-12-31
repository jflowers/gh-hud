---
tag: dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-31T03:02:27Z
identity: dispatch-20261231T030227-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/8d8c9f42-5e97-4cde-96c3-3630fa59ec2b.json"
  - "CHANGELOG.md"
  - "internal/dispatch/supervisor_run.go"
---

When a changelog or README names the run surfaces a security payload covers, verify each named surface against the function that actually builds its environment — a repo can have several env-building paths that look alike in docs. In gh-hud's opencode v2 confinement change, dispatch panes and supervisor runs are both "v2 launch surfaces", but they are built by different functions: v2PaneSetup/v2LocalEnv call v2DispatchConfigFile and export OPENCODE_CONFIG (the deny payload), while supervisorEnvForMajor only maps OPENCODE_DISABLE_PROJECT_CONFIG to OPENCODE_CONFIG_PROJECT_DISABLE and carries no config file. The CHANGELOG bullet "for dispatch panes and supervisor runs" attached the config-file mechanism to supervisor runs, which never receive it — while the README beside it stated the accurate version. The check that catches this: for every surface a doc names, grep the env builder for that surface and confirm the payload's env var actually appears.
