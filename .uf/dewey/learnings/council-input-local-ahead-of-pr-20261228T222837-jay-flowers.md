---
tag: council-input-local-ahead-of-pr
author: jay-flowers
category: gotcha
created_at: 2026-12-28T22:28:37Z
identity: council-input-local-ahead-of-pr-20261228T222837-jay-flowers
tier: draft
as_of: "gh-hud@7729aa287581e61021a4effd357510b5b21a9b06"
evidence:
  - ".opencode/commands/uf.review-council.md"
  - ".uf/artifacts/dispatch/176719b3-10e0-474f-be76-0d9eeb043dcf.json"
---

In gh-hud on branch opsx/don-t-lose-a-valid-supervisor-answer-to (2026-12-28), resuming /uf.unleash after an unpushed red-CI fix commit on a branch with an open PR: the review council's input context must be the local path (capture_review_diff mode base — kind local, pr_number null, head_sha the local HEAD), not the PR path. The PR path freezes the remote headRefOid, which was the pre-fix commit that fails the Gaze gate, so the council would have re-reviewed stale code in a throwaway worktree. The local dispatch instead reviews the fixed head, its approving artifact records that head SHA, and uf.unleash resume detection (code requires the recorded head SHA to equal current HEAD) marks code-review complete. Same round also showed that dispatching with all local gates green (make ci exit 0, gaze crap under the threshold-15 gate, vibe-check diff --gate APPROVE) passed in pre_flight_results produced a clean first-pass council approval: 6/6 reviewers APPROVE, zero findings, zero advisories (artifact .uf/artifacts/dispatch/176719b3-10e0-474f-be76-0d9eeb043dcf.json).
