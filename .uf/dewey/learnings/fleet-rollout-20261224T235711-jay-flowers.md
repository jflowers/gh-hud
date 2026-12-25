---
tag: fleet-rollout
author: jay-flowers
category: gotcha
created_at: 2026-12-24T23:57:11Z
identity: fleet-rollout-20261224T235711-jay-flowers
tier: draft
as_of: "gh-hud@94945ce7d338de43627e6f629fc6ac8d9cda1371"
---

Splitting an overloaded control late in a PR strands every prose surface that names the old command. gh-hud PR #858 split `gh-hud rollout retry` into retry (failures only) and retry-held (hold release); the split updated every compiler-checked surface (rollout.go, mcp.go, hub wiring, README, CHANGELOG) but the static-IP hold notification still told the operator to run `gh-hud rollout retry` — the one command the split made incapable of releasing the hold — and the file-header comment still described a single r press as the release. The test made it worse: it asserted strings.Contains(note, "gh-hud rollout retry"), a substring the correct "retry-held" also matches, so it pinned nothing. Rule: when splitting or renaming a control, grep the whole change for the old command's name and audit every hit that is prose — notification bodies, doc comments, test comments — and make test assertions match the exact new command so a substring of the old one cannot pass.
