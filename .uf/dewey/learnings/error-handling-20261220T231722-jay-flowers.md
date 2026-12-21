---
tag: error-handling
author: jay-flowers
category: gotcha
created_at: 2026-12-20T23:17:22Z
identity: error-handling-20261220T231722-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

Fixing a zero-state collision with "-1 sentinels in the error path" needs an explicit discriminator: the read-error branch cannot tell "never successfully read" (zero value) from "last successful read said 0 updates" — Pending==0 is both, and MacOS is not a reliable witness either (an up-to-date Mac exports softwareupdate samples summing to 0). Track read-success explicitly (a ReadOK field, or Read advancing only on success with a separate attempt time) and pin Read's post-failure value in tests: the struct doc says Read is when the standing metrics were read, but the error path stamps the failed attempt's time, so weeks of failures never look stale and no test notices.
