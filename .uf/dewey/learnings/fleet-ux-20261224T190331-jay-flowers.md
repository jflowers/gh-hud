---
tag: fleet-ux
author: jay-flowers
category: pattern
created_at: 2026-12-24T19:03:31Z
identity: fleet-ux-20261224T190331-jay-flowers
tier: draft
as_of: "gh-hud@936511aac32e459a516d2391a246b266e6ff5700"
---

Armed double-press already guards one fleet bypass (SkipWait: skipWaitArmed+skipWaitWindow). Reusing that guard — or scoping a destructive state transition to its own confirmation — keeps safety holds from piggy-backing on unrelated retry keys; one key collapsing Failed+ Held into one switch is an SRP/DRY anti-pattern.
