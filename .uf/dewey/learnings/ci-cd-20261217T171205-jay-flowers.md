---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-17T17:12:05Z
identity: ci-cd-20261217T171205-jay-flowers
tier: draft
as_of: "gh-hud@d772b819952fcbdc91ef48c977663954d955d7bd"
---

Quality-threshold ceilings added to a CI report job must be validated by the introducing PR's own gated run passing, not by an earlier baseline measurement. gh-hud PR #459 set max-crapload 240 / max-gaze-crapload 25 from a gaze v2.9.0 measurement at master dbf889d (CRAPload 232, GazeCRAPload 23, 2092 functions), but the PR's own run — changing no Go code — measured CRAPload 239/240 (PASS) and GazeCRAPload 65/25 (FAIL): master had grown to 2134 functions and GazeCRAPload 65, so the gate was born red by 40 points and would stay red after merge. A completed run of the gated job proves the reusable-workflow input contract; only a passing run validates the ceiling values. When the check is advisory (excluded from CI OK), a red run never surfaces in the merge gate — fetch the failed-step logs and read the threshold result lines (e.g. 'CRAPload: 239/240 (PASS)') before documenting the ceilings as 'a little above baseline'.
