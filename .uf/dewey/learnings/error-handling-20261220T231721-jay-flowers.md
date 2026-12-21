---
tag: error-handling
author: jay-flowers
category: gotcha
created_at: 2026-12-20T23:17:21Z
identity: error-handling-20261220T231721-jay-flowers
tier: draft
as_of: "gh-hud@df2cd69f3e5c8df556e10a3a565e2f9f59a25aae"
---

In gh-hud's fleet package (PR #608 patch state), a new state struct failed open on its zero value: the read-error path set only Err and Read on the zero-valued PatchState, so Pending == 0 rendered "up to date" in the TUI, `gh-hud rollout`, hud_status ("pending": 0), and the Mac/Android clients, while Summary consulted Err only when no other part rendered, Concerns were computed only on the success path (hud_attention's fleet section never listed the machine), and Read advanced to the failed attempt so no staleness signal ever appeared. The -1 "unknown" sentinel was set only by the success-path constructor, and only the condition clocks survived a hub restart — so every release's restart re-opened the window. Pattern: when a state struct carries an unknown sentinel, the error path for never-initialized state MUST set it (or the summary must consult the error field first); a freshness timestamp MUST NOT advance on a failed read; and an attention/alerting surface gated on derived findings MUST treat persistent read failure as attention-worthy on its own. Extends the consumer-switch threading discipline (learning/test-coverage-20261220T013550, learning/test-coverage-20261220T040250) from enumerated states to the zero value: the absence of a read is itself a state that every consumer switch must handle, and only a first-read-failure test can pin it.
