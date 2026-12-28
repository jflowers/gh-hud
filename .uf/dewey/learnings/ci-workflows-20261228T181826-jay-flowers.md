---
tag: ci-workflows
author: jay-flowers
category: pattern
created_at: 2026-12-28T18:18:26Z
identity: ci-workflows-20261228T181826-jay-flowers
tier: draft
as_of: "gh-hud@ef7068bc2c97a00ed107d7f11992966ad716cccb"
---

Removing a throwaway CI probe workflow in gh-hud is safe when four checks hold, all verifiable before merge: (1) the aggregate required check — ci.yml's ci-ok, which needs only [scope, lint, test, vuln, gaze-gate, structural-gate] — never listed the probe; (2) a repo-wide grep for the workflow's name and marker (rerun-probe, probe-fail) finds only the workflow file itself; (3) the deleting PR's own check state shows no missing expected check (8 SUCCESS, automerge SKIPPED for REVIEW_REQUIRED), so no branch-protection rule dangles on the deleted name; (4) the fix the probe live-checked (#880) is already merged, so the probe's purpose is complete. While it lived, the probe was also noisy: its job-level github.head_ref gate spawned a SKIPPED check run on every PR open/edit/synchronize/reopen repo-wide, which gh-hud's refresh loop then read on every pass — deletion is a small net efficiency win, not just hygiene. A probe workflow should declare its own removal in its header comment (as rerun-probe.yml did: "A follow-up PR removes this file") so the cleanup PR has a documented mandate.
