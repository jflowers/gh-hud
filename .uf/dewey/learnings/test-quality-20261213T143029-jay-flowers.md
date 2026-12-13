---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-13T14:30:29Z
identity: test-quality-20261213T143029-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
---

When testing a bounded resource walk (a scan whose pages and per-item reads share one budget), pin two boundary spellings, not one: the past-the-bound case, where a stop mid-walk must answer a distinct honest fallback, and the exactly-spent case, where consuming the budget while completing the full window must keep the ordinary path's answer. gh-hud #325's case_rerun_test.go does exactly this: TestRerunCheck_StopsAtItsWholeTapReadBound proves a lured page is never read past the bound and the third branch never starts, TestRerunCheck_ZeroMatchesPastTheBoundAnswerTheHonestSpelling pins the bound-stopped zero-match spelling, and TestRerunCheck_AWindowSpentExactlyKeepsTheScopesSpelling proves a scan that spends the budget exactly on the last run of its last page keeps the full-window spelling. A lazy implementation that keys the fallback off a bare 'budget spent' flag would misfire the exactly-spent case, claiming a bound it honored. Assert the recorded call count equals the bound in both cases so the two spellings cannot drift together.
