---
tag: bot-detection
author: jay-flowers
category: gotcha
created_at: 2026-12-23T18:19:20Z
identity: bot-detection-20261223T181920-jay-flowers
tier: draft
as_of: "gh-hud@c31d31c110483d7db8112580c2cfa523771a87ef"
---

In gh-hud, two components decide "who is a bot" for review threads and their definitions must agree: internal/model counts threads (BuildPRItem → threadAuthor.isBot feeding BotThread/BotThreadOpen and the "review threads need you" case) while internal/dispatch's readThreads filters which threads a supervisor can draft replies for. readThreads counts any GitHub app (__typename == "Bot" or a [bot] login suffix); before PR #764 the model matched only known_bots logins, so an app outside known_bots (CodeRabbit) opened a "needs you" case whose threads the drafter silently skipped — a case nobody could act on. The fix reads __typename in the threads GraphQL query (threadFields) so both components key off GitHub's own app flag. Any future change to either side's bot definition should check the other.
