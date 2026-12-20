---
tag: release-cutting
author: jay-flowers
category: gotcha
created_at: 2026-12-20T23:53:35Z
identity: release-cutting-20261220T235335-jay-flowers
tier: draft
as_of: "gh-hud@858aba1118fd98c84e84effb545d4c47f8e4aaf1"
---

In gh-hud, when an operational signal derives a count-based gate or a summary from GitHub's compare endpoint, remember the endpoint caps its commits array at 250 while ahead_by stays exact (internal/releases releases.go's Pending tally, PR #553). A tally built only from the payload is silently partial once a repo is more than 250 commits ahead: the min_changes gate can read "no user-facing work" exactly when the backlog is largest, and the supervisor brief and tag suggestion inherit the undercount. Gate on the unbounded field (ahead_by) and treat payload tallies as "at least" — or flag partiality when ahead_by exceeds len(commits).
