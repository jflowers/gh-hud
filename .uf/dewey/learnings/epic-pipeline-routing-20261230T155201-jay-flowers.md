---
tag: epic-pipeline-routing
author: jay-flowers
category: gotcha
created_at: 2026-12-30T15:52:01Z
identity: epic-pipeline-routing-20261230T155201-jay-flowers
tier: draft
as_of: "gh-hud@ed2f011d188b2643a4eade57016f0f5417e336d4"
---

gh-hud epic-pipeline-routing: when a resolver gains a label-aware input, the per-call cost of the epic lookup matters as much as the logic. This PR fixed the hot path — queue.go Plan resolves one approvedEpics() pass shared by notePiecePipeline and epicRows (avoiding the O(rows × epics) clone-per-row the dispatch-hot-path learning flagged), and fullsendCasesLocked scans d.epics directly under the lock it already holds. But fullsendOwnsPR still funnels per coder-bot PR through piecePR → approvedEpics() → Epics() — a full deep-clone of all epic state under d.mu — for its six per-item callers (coord queue pass, autoStart, gatePiece, fullsend_runs, fullsend_fixrun, stallOf), and gatePiece then re-locates the same epic under lock in pieceEpicLocked, resolving twice per gate check. The coderBotPR cheap pre-check bounds the cost to fullsend's own open PRs; threading one resolved-epics pass per sweep (the queue.go pattern) is the remaining follow-up.
