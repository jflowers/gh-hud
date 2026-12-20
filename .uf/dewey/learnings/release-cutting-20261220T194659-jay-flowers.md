---
tag: release-cutting
author: jay-flowers
category: pattern
created_at: 2026-12-20T19:46:59Z
identity: release-cutting-20261220T194659-jay-flowers
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

A destructive GitHub operation dispatched via workflow_dispatch converges safely on retry when the pre-dispatch plan includes an "is one already going" check: gh-hud's CutRelease re-plans at cut time, and the running check (active workflow runs) doubles as the double-dispatch guard — a client that lost the response and re-runs gets refused with the live run's URL instead of cutting twice. Pair it with a per-repo in-flight mutex for the window before the run is visible on GitHub, and with the receiving workflow's own preflight as the final backstop.
