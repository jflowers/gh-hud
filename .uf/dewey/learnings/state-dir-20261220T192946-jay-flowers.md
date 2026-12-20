---
tag: state-dir
author: jay-flowers
category: pattern
created_at: 2026-12-20T19:29:46Z
identity: state-dir-20261220T192946-jay-flowers
tier: draft
as_of: "gh-hud@737057e6028fb11cd20558799b5b34fdd94f601d"
---

In gh-hud's dispatch package, every state-dir JSON file (proposals.json, decisions.json, release-snoozes.json) silently swallows read/parse errors and returns empty — but the operational weight of that swallow differs by what the file holds. Proposals and decisions self-heal: the supervisor regenerates them on the next pass. Release-snoozes.json (PR #550) holds explicit user intent that only the user can re-enter, so a corrupt file drops every standing snooze at once, re-opens all release_due cases, re-fires desktop alerts, and the next write permanently clobbers the file — with no log line anywhere. When adding a state file, ask what regenerates it: files holding user intent need at least a logged read failure, and reviewers should check which category a new state file falls into before accepting the silent-swallow pattern.
