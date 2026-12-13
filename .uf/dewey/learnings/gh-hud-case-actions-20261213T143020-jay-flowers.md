---
tag: gh-hud-case-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-13T14:30:20Z
identity: gh-hud-case-actions-20261213T143020-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
---

In gh-hud, the durable case-action audit (StateDir/actions-audit.jsonl) is written only by the api.Server handlers, which are reached through api.Client; hub.Hub.ExecuteCaseAction itself writes just Logf. Any surface that calls the hub in-process (the default embedded TUI, or tests) therefore bypasses the durable record entirely. When adding an in-process action surface, route it through the API/audit layer or move the AuditWriter down into the hub behind an interface, otherwise the README's \"one line per attempt\" guarantee silently fails for the most common run mode.
