---
tag: release-cutting
author: jay-flowers
category: gotcha
created_at: 2026-12-24T22:08:19Z
identity: release-cutting-20261224T220819-jay-flowers
tier: draft
as_of: "gh-hud@decd3dc9de95df235720a1d4a021a09139741d30"
---

In gh-hud's internal/releases, any GitHub read whose result gates an automatic action must treat a full first page as unconfirmed: the release gate's rule 5 reads repos/{repo}/actions/runs/{id}/attempts/{n}/jobs?per_page=100 in one request, so a run with more than 100 jobs hides failed jobs beyond page one and the gate approves anyway — the only rule in approve.go where partial data passes silently while every unreadable input elsewhere refuses. The repo's own precedent (TestCICheck_ReadsEveryPage, the 250-commit compare cap in the due tally) is to walk every page or gate on the unbounded field; single-page reads are fine for display, not for a fail-closed check.
