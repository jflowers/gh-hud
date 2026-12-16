---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-16T14:17:27Z
identity: test-quality-20261216T141727-jay-flowers
tier: draft
as_of: "gh-hud@01864280fbf4756a7218036fb03d9e912e8173ab"
---

In gh-hud's dispatcher, a retry/recovery arm that re-issues an action another path already caps (rounds, budgets, waits) must port the cap check and its boundary test rows in the same change. PR #359's stall sweep proved the pattern by omission: stallOf's TaskReview branch (stallGateFix, internal/dispatch/recover.go:118) granted a /fs-fix retry with no gateRounds count while its sibling stallFix arm refused past fullsendFixRounds — and because no test constructed a gateReview with Fix set, the suite could not fail either way. Boundary rows to pin: at the cap (refuse — no "auto retries" note, nothing posted), one below the cap (retry once), and the excluded sub-case (advisory fixes don't count toward gateRounds — the counting must mirror gateStage's non-advisory loop at fullsend_gate.go:176-181, not a plain len()). Also assert the bookkeeping after a retry: recordGateFix overwrites the matched review's Fix time rather than appending, so a sweep retry never increments the rounds counter — a rounds-count assertion after the retry catches that class of cap blindness.
