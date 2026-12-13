---
tag: observability
author: jay-flowers
category: pattern
created_at: 2026-12-13T13:52:44Z
identity: observability-20261213T135244-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - ".uf/artifacts/dispatch/ff8c0631-71b2-4c65-a788-5d0a0bb7c4f7.json"
  - "internal/api/server.go"
  - "internal/hub/commands.go:468"
  - "internal/ui/app.go:87"
---

Durable audit/telemetry must be emitted at the domain boundary (the hub's action method), not at the transport handler. gh-hud #322 wired `actions-audit.jsonl` only into `api.Server` handlers, so the in-process TUI path (`hub.Backend` → `Hub.ExecuteCaseAction`, CallerLocal) never reached the durable log, contradicting the spec's FR-019 'every attempt' and starving the SC-008 adoption proxy measured from that log. Rule: if a success criterion is measured from a durable record, emit that record where every caller funnels, or explicitly document and exclude the internal caller path and adjust the metric.
