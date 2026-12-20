---
tag: state-dir
author: jay-flowers
category: gotcha
created_at: 2026-12-20T20:42:20Z
identity: state-dir-20261220T204220-jay-flowers
tier: draft
as_of: "gh-hud@449c0dba24e9980c369c65072f732d3a99d7488e"
---

In gh-hud's dispatch package, writeAtomic (supervisor.go) writes state files through temp+rename but returns only a bool, discarding the os.WriteFile/os.Rename error cause. Callers that surface failures to users — SnoozeRelease's "write <path>" — can name the file but not the cause: disk-full, permissions, and read-only mounts all read identically. New state-file call sites that report errors to operators should preserve the cause: return the error from the helper (or log it at the call site) and wrap with %w.
