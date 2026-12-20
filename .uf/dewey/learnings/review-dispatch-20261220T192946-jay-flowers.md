---
tag: review-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-20T19:29:46Z
identity: review-dispatch-20261220T192946-jay-flowers
tier: draft
as_of: "gh-hud@737057e6028fb11cd20558799b5b34fdd94f601d"
---

Reviewing stacked gh-hud PRs (release-* slice branches), the session's working tree can sit on a branch that predates the PR's own base, so filesystem reads used to check "pre-existing" state (go.mod indirect markers, CHANGELOG precedent entries, package imports) can be stale twice over: they miss both the PR's changes AND earlier merged slices the base already contains. Cross-check against the diff manifest's changed-file list first — a file absent from the diff is identical at base and head but may differ from the working tree (go.mod's x/mod marker, the CHANGELOG's #549 entry), and a file the diff modifies shows the base state only in its context lines. Verified during PR #550 review: the working tree lacked both slice 1's cut.go and slice 2's release_due.go while the PR base contained slice 1.
