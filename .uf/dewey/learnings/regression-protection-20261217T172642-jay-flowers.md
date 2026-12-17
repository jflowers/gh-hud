---
tag: regression-protection
author: jay-flowers
category: pattern
created_at: 2026-12-17T17:26:42Z
identity: regression-protection-20261217T172642-jay-flowers
tier: draft
as_of: "gh-hud@3473a0c14ac96e2795623465b292157c0dc28150"
---

When a fix makes Go-generated shell/awk portable to a platform the PR CI matrix excludes (gh-hud: PR CI is ubuntu-only, macOS runs post-merge on master per ci.yml:74-77), execution-based parity tests cannot enforce the portability constraint — the host awk (gawk/mawk) accepts constructs the target dialect rejects (BSD awk reads 0x7F as 0 followed by a variable named x7F; BSD realpath has no -e). Pin such constraints with static content assertions on the generated program text — e.g. regexp.MustCompile(`0[xX][0-9A-Fa-f]+`).MatchString(siblingChurnAwkProgram) must be false, and no `realpath -e` anywhere in the generated script — so the gating platform fails the moment a non-portable construct returns. Presence assertions on only some changed sites leave partial reverts undetected; prefer a general rejection over per-string absence checks. This is the dialect-level sibling of learning/test-hermeticity-20261216T212125-jay-flowers: pinning LC_ALL fixed the harness environment, but the harness still executes the host awk dialect, and the gating CI never runs the target dialect.
