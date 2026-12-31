---
tag: operational-documentation
author: jay-flowers
category: gotcha
created_at: 2026-12-31T03:02:18Z
identity: operational-documentation-20261231T030218-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/a9f3b364-7416-4700-a7fc-ac3384967f67.json"
  - "README.md"
  - "CHANGELOG.md"
---

When a pre-start gate and a CI live test split the proof of one requirement, operator-facing docs must say which half each covers. In gh-hud's v2 confinement change, the README and CHANGELOG credited the per-dispatch confinement probe with `..`-traversal and checkout-symlink denial observations that only the linux-gated live tests make — the probe's loop runs the direct-path, subagent, instructions-load, config-competition, internal-allow, and control scenarios. The runtime gate and its enforcement were correct, and the pinned binary was checksum-identical to what CI proved, so no runtime gap existed; the defect was prose written from the requirement instead of from the scenario loop. Write gate documentation by enumerating the gate's actual scenario set, and name the test that carries the rest of the proof.
