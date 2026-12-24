---
tag: fleet-rollout
author: jay-flowers
category: decision
created_at: 2026-12-24T18:39:29Z
identity: fleet-rollout-20261224T183929-jay-flowers
tier: draft
as_of: "gh-hud@7921c95c2f090ff40911cc032de9a3b36bc3a0c6"
---

In gh-hud's fleet, a human-in-the-loop hold must not be released by an overloaded control without its own confirmation arm. The static-IP hold (StateHeld) exists precisely because applying the change over ssh severs the connection mid-run, yet its release was wired onto the same Retry key/CLI action used for routine failure retry: one `r` press releases both failed and held machines at once, and the header chip renders Failed before Held, so when both exist the held machine is invisible and the press meant for the failure silently releases the hold. The repo's own precedent — skip-wait requires an armed double-press ("press s again to skip the drain wait") for a less-consequential action — sets the bar: when adding a release path for a hold whose failure mode requires console recovery, either scope the control (first press acts on failures and names the held machine, second press releases it) or arm it with the same double-press window.
