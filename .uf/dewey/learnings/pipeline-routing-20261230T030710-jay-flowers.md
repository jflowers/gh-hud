---
tag: pipeline-routing
author: jay-flowers
category: pattern
created_at: 2026-12-30T03:07:10Z
identity: pipeline-routing-20261230T030710-jay-flowers
tier: draft
as_of: "gh-hud@95dbf7de737dbfad407cd48124a668e31bf68da2"
---

When a resolver gains a new input, audit every helper that strips that input to answer the old question — not just the resolver's call sites. gh-hud's Dispatcher.pipelineFor became label-aware (epic labels pick the pipeline) while pieceRunner still calls EpicsConfig.PipelineFor(nil, repo), so every fullsend gate downstream of pieceRunner — epicRows' viaFullsend triage/placement gates and fullsendOwnsPR's coder-bot-PR ownership — kept answering from the org-only resolution. Result: a label mapping to a fullsend pipeline in a non-fullsend org posts /fs-code on triage-held pieces and leaves fullsend's PRs outside the fullsend machinery; the advertised org-fullsend + labeled-lean case misfires the same gates the other way. The config-level doc comment on the stripped helper documented the limitation, but nothing flagged its divergent consumers.
