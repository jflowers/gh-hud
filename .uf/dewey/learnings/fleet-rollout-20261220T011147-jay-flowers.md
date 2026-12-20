---
tag: fleet-rollout
author: jay-flowers
category: gotcha
created_at: 2026-12-20T01:11:47Z
identity: fleet-rollout-20261220T011147-jay-flowers
tier: draft
as_of: "gh-hud@9d32649206b3f3c55406ac49d312d2ea3f059222"
---

In gh-hud's fleet, a rollout step that persists as `draining` and re-runs after a hub restart is only safe if the re-run cannot race an interrupted prior run. RunFull's local process group dies with gh-hud only on graceful cancellation (inGroup sets cmd.Cancel; no Pdeathsig), so a hard-killed hub (SIGKILL, power loss) orphans the bootstrap and its SSH session while the remote work keeps running — and loadPersisted then restores the machine to draining with its reason intact, so the resumed rollout re-runs the step against the live orphan. Idempotency of completed work ("does nothing it's done already") does not cover racing a survivor; heavier-than-apply steps need a single-flight guard (non-blocking flock in the bootstrap or the remote script, lock-held reported as a FAIL verdict naming the prior run) or a documented re-entrancy requirement in the script contract.
