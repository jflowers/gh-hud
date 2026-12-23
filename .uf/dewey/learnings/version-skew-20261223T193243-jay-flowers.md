---
tag: version-skew
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:32:43Z
identity: version-skew-20261223T193243-jay-flowers
tier: draft
as_of: "gh-hud@1fb37f5c06b051982c0e9cefaf7e4755b08d379d"
---

A protobuf client that hard-gates a feature on a newly added response field silently disables that feature against a server one version older: missing message fields decode to zero values, which the gate reads as a real state. In gh-hud PR #771, CutPlan.canCut gained a !sha.isEmpty requirement on ReleasePlanResponse.sha, so a cask-auto-updated Mac app facing a launchd hub that predates the field shows Release… disabled for every repo, all checks green, no message — while the codebase already had an established skew pattern it didn't apply here ("This hub is too old to say which rules decide each task. Update the hub to see them.", ItemDetail.swift). Whenever a hub-client gate keys on a field the hub only recently started sending, an empty value must mean "old hub — degrade with an explanatory message or a safe fallback (e.g. send head, which both hub versions handle)", never "feature off". Hub and app upgrade on independent schedules: the hub is a long-running daemon (gh-hud serve under launchd), the Mac app auto-updates from the brew cask.
