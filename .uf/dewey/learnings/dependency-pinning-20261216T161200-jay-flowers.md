---
tag: dependency-pinning
author: jay-flowers
category: pattern
created_at: 2026-12-16T16:12:00Z
identity: dependency-pinning-20261216T161200-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
---

Reviewing a CI reusable-workflow pin bump decomposes into four checks, each with a distinct evidence source: (1) SHA resolves and the input contract holds — proven by the affected job running green at the PR head (an unknown `uses:` SHA fails before any step runs); (2) the version input names a real upstream release — proven by the green in-job tool install, since the install step fetches exactly that version; (3) SHA↔tag correspondence — never proven by CI, because a green run at an arbitrary commit says nothing about which tag names it; in gh-hud it is also unverifiable locally because .uf/sibling-repos.yaml declares siblings: [] and reviews run without network, so it must rest on recorded authoring-time derivation (CI-002) or on declaring the tool repos as siblings; (4) bump completeness — proven by repo-wide greps for old/new SHA prefixes and version strings, which also confirm the lockstep invariant documented in both workflow headers ("bump the SHA and version together"). In gh-hud the only skewable surfaces are the gaze job's inputs (coverage-artifact, coverprofile, gaze-version, go-version) and the vibe-check job's version input, and prior learnings (001-supervisor-case-actions-20261213T143735, ...T143745) show both tools' release histories carry structural gotchas — gaze's /v2 module-path install quirk and vibe-check's generated-code LCOM blindness — worth re-checking on every bump.
