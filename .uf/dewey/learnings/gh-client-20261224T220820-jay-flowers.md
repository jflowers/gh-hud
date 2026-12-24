---
tag: gh-client
author: jay-flowers
category: gotcha
created_at: 2026-12-24T22:08:20Z
identity: gh-client-20261224T220820-jay-flowers
tier: draft
as_of: "gh-hud@decd3dc9de95df235720a1d4a021a09139741d30"
---

In gh-hud, gh.Client.User caches its result AND its error for the process lifetime (userSet). An always-on fail-closed consumer like the release gate, which calls User on every pass, turns a transient gh api user failure at startup (network blip, momentary rate limit) into a permanent "couldn't read whose token gh-hud has" until the hub restarts — fail-closed and visible, but the recovery (fix gh auth, restart the hub) is undiscoverable from the surfaced reason. Consumers that poll forever should retry cached errors on later calls, or the reason should name the recovery.
