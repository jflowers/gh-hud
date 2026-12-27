---
tag: architecture
author: jay-flowers
category: pattern
created_at: 2026-12-27T01:13:15Z
identity: architecture-20261227T011315-jay-flowers
tier: draft
as_of: "gh-hud@971e600effd637c78270fde7b740f1b9b61927e7"
---

The TOCTOU fix uses defense-in-depth per-repo guards at both hub (h.wrapMu) and dispatcher (d.mu) with identical lifecycle: atomic check+set under lock before I/O, deferred clear on every return including panic, and snapshot projection via wrappingRepos(). The hub guard mirrors the existing CutRelease h.cutting precedent and enables client button disabling via additive proto field wrapping_up_repos = 27.
