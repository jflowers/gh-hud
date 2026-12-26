---
tag: uf-unleash
author: jay-flowers
category: gotcha
created_at: 2026-12-25T23:17:40Z
identity: uf-unleash-20261225T231740-jay-flowers
tier: draft
as_of: "gh-hud@cb82016b48177c58ccd9a69fd69a5c90ca162d68"
evidence:
  - "openspec/changes/dedupe-posix-shell-quote/"
  - "uf.unleash"
---

Delegating /opsx-propose from a session sitting on main leaves the OpenSpec change artifacts untracked on main: the command writes openspec/changes/<name>/ files but never creates the opsx/<name> branch, so the /uf.unleash branch gate still reports ON_MAIN afterward. Recovery: verify the artifacts exist untracked, create the opsx/<change-name> branch, commit the artifacts there, then re-run the branch gate — do not treat the missing branch as a child failure.
