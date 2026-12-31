---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-31T21:30:02Z
identity: dispatch-20261231T213002-jay-flowers
tier: draft
as_of: "gh-hud@5b6343920a53c6b56794574dc73e31d1331ac737"
---

A per-dispatch temp file handed to a child process through an env var (OPENCODE_CONFIG=<path>) has no owner-tracked cleanup: the dispatcher writes it, the child reads it, and nothing removes it when the run finishes, so a long-running dispatcher leaks one file per dispatch into TMPDIR — often tmpfs, so RAM — and the files survive restarts. In-memory per-run keys need delete-on-finish discipline (gh-hud round-10); per-run files need the same, plus the path recorded on the run's record so the finish and cancel sites can reclaim it.
