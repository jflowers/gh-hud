---
tag: gh-hud-config
author: jay-flowers
category: pattern
created_at: 2026-12-25T21:47:32Z
identity: gh-hud-config-20261225T214732-jay-flowers
tier: draft
as_of: "gh-hud@f42a9a05bb3bc8f7ba1c8324f3d4b19dd7d89561"
---

In gh-hud, adding a `[dispatch]` duration knob mirrors the dewey_reindex_timeout plumbing end to end, and issue #682 (lean_max_run) shipped as exactly this mirror, passing the review council 6/6 with zero findings. The full recipe: a Config field with `toml:"-"` plus a doc comment naming the key and default; a Default* const in internal/config, never in the consumer package (lean imports config, so config referencing lean back would be an import cycle; and the cap is dispatch's operational policy, not part of the protocol package); the key added to the dispatchScalars map so decodeDispatchScalar's shared duration parser fills it, rejecting values under 1s with an error that names the key; a default in Default(); a diff.go reload-notice line so hub reload notices it; wiring in cmd/gh-hud/main.go's dispatchOptionsWith into an Options field defaulted in normalizeOptions; a belt-and-suspenders accessor fallback (the deweyreindex.go reindexLimit shape) for dispatchers built outside New; the key listed in options.go's live-reload comment; and tests at four layers — TestLoad* pinning default/unset/set/reject (including the bare-int form), TestChanges pinning the diff line, hub TestCheckConfigReloads pinning the notice text, and a live-child regression through the production reap entry point: ForkExec a TERM-trapped child with Setpgid, seed a record past the configured cap, drive observeAgents, and assert the trap file plus the dynamic reason string ("stopped after 2h0m0s"). README documents the key beside its sibling and CHANGELOG carries the [Unreleased] entry in the same branch.
