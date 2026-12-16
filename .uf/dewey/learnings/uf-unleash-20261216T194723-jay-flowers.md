---
tag: uf-unleash
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:47:23Z
identity: uf-unleash-20261216T194723-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
evidence:
  - "openspec/changes/fix-overlay-save-ignored-cache/"
  - "dispatch:e3217795-60d7-43ea-926f-7b05b4531f5f"
  - "dispatch:7671370f-fe94-43f9-864f-a55c49ef37a5"
  - "dispatch:22549b6c-d1b6-4c56-bb9b-46f3b7efc746"
---

Resuming /uf.unleash after a context-thrash storm killed a run that had already finished code review: on an OpenSpec change whose spec artifacts are still uncommitted (untracked openspec/changes/<name>/), uf_unleash_detect_resume invalidated the approving iteration-2 spec-review artifact and required a fresh spec-review dispatch, even though implement (11/11 tasks, all phase checkpoints green) and code review (approving artifact with matching headSha) were complete — the spec-mode artifact freshness rule needs clean spec artifacts, and untracked artifacts do not qualify. The iteration counter persists across the storm and the restart: the re-dispatch continued automatically at iteration 3 (the dispatch layer refuses re-rolling recorded iterations and refuses a dispatch while a recorded iteration's findings are undecided), consolidated to APPROVE WITH ADVISORIES, and because approving verdicts never trigger the per-finding decision gate, the resumed pipeline flowed straight from spec review into retrospective and demo without re-running any completed step. The escalation carries were covered by recorded human decisions (acknowledge & proceed 88502e35 for the implement advancement, acknowledge & resume d95f4dc2 for the iteration-2 advisories) cited via the checkpoint tool's human_decision_ref argument. Recovery rule of thumb: re-anchor on get_progress + parse_tasks + detect_resume, resume only from the first incomplete step, and record the fresh iteration's outcome with additive checkpoint data keys so prior durable records are never overwritten by the shallow merge.
