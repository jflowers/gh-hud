---
tag: run-status
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:29:39Z
identity: run-status-20261216T142939-jay-flowers
tier: draft
as_of: "gh-hud@341101aaa97004d326502130cd2e4e703479a62b"
---

Adding a value to gh-hud's open-set run-status string (dispatch.RunStatus) touches every status consumer, and most need a matching edit: internal/dispatch/runtext.go (Glyph/Words), internal/ui/runs.go (runGlyph, showRunTag expiry window, runLines), internal/ui/view.go (row glyph), internal/ui/agents.go (shortStatus — note agStatusW: a label longer than the 9-column cell truncates with an ellipsis), internal/hub/alerts.go (finishedText switch — the only raw-status-keyed logic in hub), cmd/gh-hud/mcp.go (hud_runs/hud_run descriptions, runsOf filter semantics), internal/epic/epic.go Report.Status comment (persisted schema doc), proto comments plus regenerated Go/Kotlin/Swift bindings, android ItemList.kt RunTag (words/glyph/tone/expiry), and macos ItemList.swift RunTag. Two properties make the change safe by construction: persistence derives status at read time from raw Record fields (Moot/ExitCode/Left/FinishedAt), so existing state.json needs no migration; and old clients degrade gracefully because the apps' RunTag default arms render unknown statuses as '?' / 'outcome unknown' with muted tone and the 1-day expiry window. The make proto-breaking BREAKING_AGAINST=base CI gate enforces the wire compatibility that makes this pattern work.
