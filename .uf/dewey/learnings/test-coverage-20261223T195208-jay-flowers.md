---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:52:08Z
identity: test-coverage-20261223T195208-jay-flowers
tier: draft
as_of: "gh-hud@cb2582556a40a3863703816c83735ce9c78f0769"
---

Deletion-green carry detection: when a PR threads a new metric from a reader into persistence and display, grep the carried type and field name across *_test.go — a single hit inside the PR's own new test file means every downstream carry (struct copies, projections, view mappings, json tags) has no assertion site, even when existing tests already drive those functions with fixtures that produce the value. gh-hud PR #770's RunUsage: cancel_test.go's finishRecord drives parse a real export so o.usage is non-nil, yet they assert only pre-existing fields and stay green when finish.go's rec.Usage copy (or reread.go's, Runs()'s, runOf's, or the Record json tag) is deleted. Enumerate the carries from the diff and pin each where a driving test already lives. Two scoping tells: a reflection roundtrip (convert_test.go's filler + diff) pins wire-converter carries transitively — the filler's new-type case (Float64 for RunUsage.Cost) is the fingerprint — and the reread path is the sole delivery channel for runs finished while unreachable, so its carry pin is the one whose deletion loses data permanently rather than partially.
