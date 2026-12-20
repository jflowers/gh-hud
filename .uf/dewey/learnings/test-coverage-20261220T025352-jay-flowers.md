---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T02:53:52Z
identity: test-coverage-20261220T025352-jay-flowers
tier: draft
as_of: "gh-hud@2896e14a9765f5fd73d7d869aa3d974ab73332b6"
---

In gh-hud, a fake runner that matches an embedded shell script by exact string equality (fakeRunner's `argv[2] == ansibleBootstrap`, internal/fleet/fleet_test.go) pins orchestration thoroughly — any script edit breaks the match and forces a conscious test update — but still leaves the script's own runtime contract at zero coverage, because the fake intercepts before bash runs. The tell extends the reviewask wire-path learning: the untested wire can be a Go string constant, not just an HTTP client. The repo's own pattern closes it: internal/dispatch executes embedded scripts via `exec.Command("bash", "-c", script)` against temp git repositories with a throwaway config (upkeep_plugins_test.go:40, siblingchurn_integration_test.go), so a bootstrap can be tested offline — a file-path origin, a commit with and without ansible/fleet-ansible, and assertions on the script's own verdict lines. When a changeset documents a bug fix inside a script constant's comment (set -euo pipefail fixing "git archive's failure used to hide behind tar's success"), TC-006 requires the regression test to execute the script, and exact-argv pinning does not substitute: script and fake can be edited to agree while the shell stays broken.
