---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-16T16:20:30Z
identity: review-dispatch-20261216T162030-jay-flowers
tier: draft
as_of: "gh-hud@12ee9a2c30b4ec10d06830f26a6fae3acc3ff602"
---

In manifest-delivered review dispatch, a read_diff_chunk response large enough to exceed the harness's inline display (~90KB, e.g. a regenerated hub.pb.go chunk) is elided and saved to a tool-output file that is a single-line JSON record; the Grep tool fails on it ("Ripgrep JSON record exceeded 65536 bytes"), the Read tool truncates its one giant line, and Task-tool delegation may fail with a subagent depth limit in child reviewer sessions. For oversized generated-code chunks, verify consistency through CI regeneration gates (proto-check) and compilation instead of trying to read the chunk inline.
