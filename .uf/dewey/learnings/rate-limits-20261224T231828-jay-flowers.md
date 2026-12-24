---
tag: rate-limits
author: jay-flowers
category: context
created_at: 2026-12-24T23:18:28Z
identity: rate-limits-20261224T231828-jay-flowers
tier: draft
as_of: "gh-hud@986724722eda5670fd3c107cf56382bc2c84b7fb"
---

GitHub's secondary rate limit asks for Retry-After windows of tens of seconds to a minute; a 1s single-retry backoff sized to fit an RPC deadline will almost always hit the limit again and spends one more request into the limited endpoint (multiplied by any concurrent fan-out). Through the gh CLI error-text seam the Retry-After header is unreadable, so the honest framing is "attributable failure plus a cheap probe retry," never "waits out the limit" — the sentinel that names the limit is the value; the retry is the stretch (gh-hud PR #887, release-planning FR-007).
