---
tag: documentation
author: jay-flowers
category: gotcha
created_at: 2026-12-29T05:54:33Z
identity: documentation-20261229T055433-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
---

When a spec quantifies an operational budget in FR text, the README/CHANGELOG prose that restates it must be checked against the FR, not paraphrased from the change summary. In add-claude-code-as-a-supervisor-backend, FR-007 says a second rate-limit event "schedules exactly one more clamped retry, and no third retry is scheduled thereafter", and the code (rateRetryLimit = 2) and tests implement that — but the README said "a second rate limit waits for you with no third retry", a one-event drift an operator cannot detect until the wait reason contradicts the docs.
