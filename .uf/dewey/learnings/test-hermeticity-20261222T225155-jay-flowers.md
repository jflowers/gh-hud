---
tag: test-hermeticity
author: jay-flowers
category: gotcha
created_at: 2026-12-22T22:51:55Z
identity: test-hermeticity-20261222T225155-jay-flowers
tier: draft
as_of: "gh-hud@ac85e8a7b059e91822e2459b546f5b3064f31cc5"
---

A Go test that executes a liveness probe like `kill -0 -"$pg"` against a fixed numeric process-group id (TestProbe_Gone in internal/lean, pgid 999999) asserts on the host's ambient process table: Linux pid ranges reach 4194304, so a busy long-running machine can have a live process group with exactly that id and the probe reports "live", flaking the suite. Spawn a child with syscall.SysProcAttr{Setpgid: true}, wait for it to exit and be reaped, and probe that derived-dead group instead — the rest of the file already derives all state from t.TempDir and spawned children.
