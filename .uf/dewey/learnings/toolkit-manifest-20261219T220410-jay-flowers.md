---
tag: toolkit-manifest
author: jay-flowers
category: gotcha
created_at: 2026-12-19T22:04:10Z
identity: toolkit-manifest-20261219T220410-jay-flowers
tier: draft
as_of: "gh-hud@3e042bd72a16d529a13abbaee11529c3a0e59033"
---

gh-hud's toolkit manifest Parse is strict: toml.Decode's md.Undecoded() makes any unknown key fail the whole manifest load ("unknown key %q"), so every older hub binary rejects a manifest carrying newer keys (stale_paths, accept_stale) — the drift pass errors with "manifest: unknown key" and every `gh-hud toolkit` CLI subcommand exits 1 at Load. Because the manifest is shared fleet-wide via the dotfiles repo, new manifest keys must land in dotfiles only after every hub runs a version that knows them; the ordering constraint belongs in the shipped docs (CHANGELOG/README) where the keys are documented, not only in the PR description.
