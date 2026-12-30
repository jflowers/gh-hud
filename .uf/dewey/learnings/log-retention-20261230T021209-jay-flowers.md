---
tag: log-retention
author: jay-flowers
category: gotcha
created_at: 2026-12-30T02:12:09Z
identity: log-retention-20261230T021209-jay-flowers
tier: draft
as_of: "gh-hud@e37202286b1721e8652212f03026d2865371d382"
---

When a new writer fans out N log files into a directory pruned by file count (gh-hud's StateDir/logs keeps supervisorKeepLogs=50), every fan-out event consumes N+1 slots of a budget sized for a single writer, shrinking the transcript-audit window for every writer in the directory. Size the retention budget for the fan-out, or give the new writer its own directory or per-prefix budget, at the moment the fan-out is introduced.
