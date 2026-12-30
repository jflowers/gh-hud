---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-30T20:33:41Z
identity: review-dispatch-20261230T203341-jay-flowers
tier: draft
as_of: "gh-hud@10d346ee91a4afb2b5cfb075badd1b37d92c6873"
evidence:
  - ".uf/artifacts/dispatch/ff20334d-1fa1-4b4b-b6ea-ae5a43eee8dd.json"
  - ".gaze.yaml"
  - "internal/dispatch/opencodev2_test.go"
---

Running /uf.unleash Step 6's Phase 1b (gaze-reporter) from inside an already-delegated child session fails: the Task tool refuses nested subagents ("Subagent depth limit reached (1)"), so the gaze-reporter agent cannot be spawned. The graceful fallback that worked: run the Gaze CLI directly (gaze crap ./internal/dispatch --coverprofile=coverage.out --format=json; budget ~9 minutes for the 1346-function dispatch package on the dev build, so a 300s bash timeout is too short) and read the scores from the JSON payload's "scores" array ("summary" carries crapload/gaze_crapload/quadrants). Two things the raw data settles quickly: Gaze's CRAP analysis scores production functions only — zero entries have _test.go files — so a test-file-only fix cannot move the CRAP/GazeCRAP gates and needs no gaze concern; and `gaze report` requires an external AI adapter (--ai=claude|gemini|ollama|opencode), which a delegated session should not invoke, so the deterministic crap/quality subcommands are the right local evidence. The informational Gaze Report slot stays non-blocking either way: record what the CLI showed and proceed to dispatch.
