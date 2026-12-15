---
tag: review-dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-15T22:59:29Z
identity: review-dispatch-20261215T225929-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
---

In gh-hud, a quick-tier /uf.unleash code review resolves no git base ref — the repository's default branch is master while resolve_base_ref only tries upstream/main, origin/main, and main — so capture_review_diff lands in uncommitted-local mode, which is the correct scope for a change left uncommitted in the working tree: the saved diff contains exactly the modified tracked files, and the input context carries uncommitted: true with base and head both at the current HEAD. Two operational companions from the 2026-12-15 run on branch quick/test-verdict-stands-guard-arms: the gaze-reporter subagent cannot be spawned from a parented child session (subagent depth limit 1), and the working fallback is running the Gaze CLI directly — `gaze report ./internal/dispatch --format=markdown --coverprofile=coverage.out`, noting gaze's packages argument does not accept a `...` wildcard suffix — to capture the informational Phase 1b report; and TestTrimOpencodeAuto in internal/dispatch/upkeep_opencode_test.go fails whenever a live herdr agent operates in the workspace, which is environmental, verified by re-running the suite with herdr hidden from PATH (the CI state).
