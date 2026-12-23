---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:21:58Z
identity: test-coverage-20261223T192158-jay-flowers
tier: draft
as_of: "gh-hud@bcbbb994450628b8586ffedc7485a4ec8c3f9e83"
---

In gh-hud, a deeply tested reader plus one tested wiring call still leaves a new record field's persistence/display fan-out unpinned. PR #770's RunUsage pinned readUsage/add/the ripwire regex and the single readOutcome wiring call, but the four one-line carries downstream — finishRecord's rec.Usage copy, rereadRecord's copy, Runs()'s Usage: r.Usage, and runOf's runView carry — plus Record.Usage's `usage` json tag had no assertion sites; each was deletable with a green suite while the #626 trial's metric silently stopped persisting or displaying. Extend the consumer-enumeration rule (learning/test-coverage-20261220T180518) from wire consumers to every assignment of the new field visible in the diff hunks, then pin each against the repo's established patterns: ripwire_test.go's runs[0].Arm assertion for Runs() fields, TestZeroValuesStayZero for nil-stays-nil on new pointer fields (the filler always allocs pointers, so only that seam catches a converter inventing values), a finishRecord/d.snapshot assertion for the record copy and its JSON tag, and a runOf assertion for the CLI view. Counter-signal worth checking before assuming the wire carry is also unpinned: the Snapshot filler round-trip (TestRoundTrip) automatically pins RunToPB/RunFromPB carries once hub.Snapshot embeds the type — the filler needing a new kind case (Float64 for Cost) is the tell that the wire path is already covered.
