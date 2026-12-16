---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T21:45:11Z
identity: test-coverage-20261216T214511-jay-flowers
tier: draft
as_of: "gh-hud@b73721d7b4b2d5efe249e86d9e86671282147309"
---

In gh-hud's per-site refusal tests, the clean-text sibling arm must derive its fixture from the production text source, never hand-write a plausible value. PR #396's TestFinishEpicRefusesToolNameInGuardedOrgs hand-set Summary="All pieces done." — but noteFinishedLocked always sets e.Summary = epic.FinishSummary(e), whose pinned footer still said "Posted by gh-hud"; the new FinishEpic guard therefore refused EVERY guarded-org finish deterministically, and the hand-written clean arm kept CI green while the workflow was broken. The same PR shows the two correct shapes: TestScaffoldTextNeverNamesTool drives the real flow and sweeps every posted line with nameguard.Names, and TestOwnTextsNeverNameTool enumerates the own-text sources in a map — the break lived in exactly the source the map omitted (FinishSummary). Audit device: for every guard site, list the production function that produces the checked text; if the clean arm's fixture is not that function's output (or the sweep map lacks that source), the arm cannot fail when the real input names the tool. Extends the guard-arm-mutation learning (test-coverage-20261215T233228): a clean arm that cannot occur in production is a guard arm tested against fiction.
