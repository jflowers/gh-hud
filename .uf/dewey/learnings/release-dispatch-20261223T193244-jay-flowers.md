---
tag: release-dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:32:44Z
identity: release-dispatch-20261223T193244-jay-flowers
tier: draft
as_of: "gh-hud@1fb37f5c06b051982c0e9cefaf7e4755b08d379d"
---

Dispatching a GitHub workflow at a pinned older commit (gh-hud PR #771's Cut): create a deterministic temporary branch (ship/release/<tag>) at the commit via POST repos/<repo>/git/refs, dispatch the workflow on it, and delete the branch in a defer with context.WithoutCancel plus a bounded timeout (30s) so cleanup survives a cancelled caller. It is safe to delete the ref while the run is executing because a workflow_dispatch run pins its head_sha at creation; the run never re-reads the branch. A create-ref failure (HTTP 422, branch left over) falls back to a force PATCH (gh api -X PATCH repos/<repo>/git/refs/heads/<branch> -f sha=... -F force=true), so a failed cleanup self-heals on the next cut of the same tag. Surface cleanup failures as a non-fatal cleanup_error ("delete it by hand") on every exit path — the dispatch already succeeded, so it must not turn a dispatched release into a command failure.
