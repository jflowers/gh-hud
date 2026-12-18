---
tag: error-handling
author: jay-flowers
category: gotcha
created_at: 2026-12-18T15:57:47Z
identity: error-handling-20261218T155747-jay-flowers
tier: draft
as_of: "gh-hud@ce8143775e72f2b0d07d9b9d617395ac170d0662"
---

Timeout synthesis should check context deadline independently of Runner error: `errors.Is(pctx.Err(), context.DeadlineExceeded)` alone is sufficient for defense-in-depth, since a non-conforming Runner that returns stale data with nil error would otherwise hide the wedge. Production ssh Runner does return error on cancel, so current fleet.go:421 is safe, but broadening the check prevents future regression.
