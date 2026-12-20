---
tag: fleet-rollout
author: jay-flowers
category: pattern
created_at: 2026-12-20T03:21:02Z
identity: fleet-rollout-20261220T032102-jay-flowers
tier: draft
as_of: "gh-hud@993b31a061e750bb2dc82d0da259ece08fc1f7a4"
---

In gh-hud's fleet coordinator, doProbe fetches the applied...target GitHub comparison exactly once per machine and threads the (Comparison, error) pair through drainReason, ansibleReason, and recordRange; TestProbeComparesOncePerMachine pins compareCalls == machine count. Any new range-derived reason must accept the threaded comparison instead of calling GH.Compare itself — an extra Compare call per probe fails the pinning test.
