---
tag: regression-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-20T20:37:44Z
identity: regression-testing-20261220T203744-jay-flowers
tier: draft
as_of: "gh-hud@449c0dba24e9980c369c65072f732d3a99d7488e"
---

A regression test for an extracted helper does not guard the call sites that were the original defect. gh-hud PR #575 added repoPath (escaping owner/name separately for REST paths, internal/dispatch/fullsend_fixrun.go) with TestRepoPath_EscapesEachSegment, but every readFixRun fixture uses the acme/app repo, for which repoPath is the identity function — reverting the two call sites to interpolate it.Repo directly keeps the whole suite green. Escaping/input-validation fixes need a hostile fixture fed through the integration path with the escaped form asserted at the boundary: run readFixRun with it.Repo="acme/a?b" and assert the fake REST client's recorded path contains "repos/acme/a%3Fb/actions/runs?", mirroring the existing created=%3E%3D assertion. Notably, the over-escaping mistake (url.PathEscape of the whole owner/name, turning / into %2F) IS caught by existing literal-substring path assertions; only the revert-to-raw- interpolation case is invisible.
