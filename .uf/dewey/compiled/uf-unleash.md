---
topic: uf-unleash
tier: draft
compiled_at: 2026-12-29T15:58:13Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - uf-unleash-20261224T221029-jay-flowers
  - uf-unleash-20261225T213505-jay-flowers
  - uf-unleash-20261225T231740-jay-flowers
  - uf-unleash-20261226T173619-jay-flowers
---

# uf-unleash

## Delegation scope and report limits

When a task is too large or its final report is unconstrained, `glm-5-3` (zai-org) delegate children can hit the reasoning cap and return `child_empty_response` with finish reason `length`; the failure is silent until dispatch validation [uf-unleash-20261224T221029-jay-flowers].

In the release-walkback-observability implementation phases, the mitigation was to give each delegation one concern (separating production edits from test-file changes), write step-by-step prompts naming the exact files and symbols, and cap the final report with a limit such as “under N words” [uf-unleash-20261224T221029-jay-flowers].

## Recovery after a delegation timeout

A `uf_delegate_command` wall-clock timeout reported as `DELEGATE_FAILED` with `child_active: true` can leave the child editing the working tree; the child may later stop mid-verification, leaving a mutation check unrun or a mutation unrestored [uf-unleash-20261225T213505-jay-flowers]. Do not re-delegate immediately: a fresh child can race the surviving session or redo work that already finished [uf-unleash-20261224T221029-jay-flowers, uf-unleash-20261225T213505-jay-flowers].

1. Read the child session tail with `db_read_session` in descending order and check the touched files’ modification times to see whether the child is still writing [uf-unleash-20261225T213505-jay-flowers].
2. Once the child is quiet, grep the touched files for the expected final state, build, and run the affected package tests before deciding whether to re-delegate; the tree may already be complete with all mutations restored [uf-unleash-20261224T221029-jay-flowers, uf-unleash-20261225T213505-jay-flowers].
3. Finish any missing mutation checks manually rather than rerunning the delegation: apply the mutation, confirm the covering test fails, restore the change, and confirm the test passes [uf-unleash-20261225T213505-jay-flowers].

## OpenSpec proposals and the branch gate

Delegating `/opsx-propose` from `main` writes untracked artifacts under `openspec/changes/<name>/` but does not create the `opsx/<name>` branch, so the `/uf.unleash` branch gate still reports `ON_MAIN` [uf-unleash-20261225T231740-jay-flowers]. Treat this as a missing branch, not a child failure: verify that the untracked artifacts exist, create `opsx/<change-name>`, commit the artifacts there, and rerun the branch gate [uf-unleash-20261225T231740-jay-flowers].

## Gaze quality analysis in nested sessions

When `/uf.unleash` code-review Phase 1b runs from an already-nested command session, the gaze-reporter agent cannot spawn because the subagent depth limit has been reached [uf-unleash-20261226T173619-jay-flowers]. A full-repo `gaze report ./...` exceeds a 10-minute local window even with a pre-generated coverprofile [uf-unleash-20261226T173619-jay-flowers]. Run the Gaze CLI directly against the changed package instead: `gaze report ./internal/releases --format=markdown --coverprofile=coverage.out` finished in a few minutes and provided the CRAPload and quality data needed for the informational phase [uf-unleash-20261226T173619-jay-flowers].
