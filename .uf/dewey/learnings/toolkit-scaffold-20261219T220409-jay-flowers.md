---
tag: toolkit-scaffold
author: jay-flowers
category: pattern
created_at: 2026-12-19T22:04:09Z
identity: toolkit-scaffold-20261219T220409-jay-flowers
tier: draft
as_of: "gh-hud@3e042bd72a16d529a13abbaee11529c3a0e59033"
---

In gh-hud's toolkit, adding an Options capability to exactly one scaffold entry point silently subjects that path to every guard the other entry points already carry. The stale_paths fix flow gained RefreshStale (coord_drift.go scaffoldAtPins) but not AllowShrink, so its force-refresh deletions reach the >500-line shrink refusal, whose message names "--allow-shrink" — a flag only the CLI scaffold accepts, and that path does not set RefreshStale, so the hint is a dead end for a stale-only fix. When wiring a new Options field into one flow, audit every guard the flow now reaches and confirm each guard's remediation is actually available on that path.
