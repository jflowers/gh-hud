---
tag: automerge
author: jay-flowers
category: gotcha
created_at: 2026-12-20T21:59:39Z
identity: automerge-20261220T215939-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

In gh-hud, model.Item.ThreadsClear() means "no threads the base branch's rules require resolved", not "no open threads": its first clause (!ThreadsRequired) is unconditionally true on a rules-free base, so open unresolved review threads block nothing gated on it there — the model package's own tests pin this as deliberate GitHub-matching semantics ("unresolved threads the rules don't hold on" → clear, rulesets_test.go). Any new merge gate that stands in for missing base rules — like the stacked-PR direct merge (internal/dispatch/automerge.go stackedMerge) — must check Thread/BotThread/ThreadsMore directly; reusing ThreadsClear silently drops the "no open threads" condition in exactly the case the gate exists for. Verified during PR #601 review: a stacked PR approved with an unresolved thread merges because ThreadsClear short-circuits on the rules-free base.
