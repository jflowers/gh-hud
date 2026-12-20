---
tag: operational-documentation
author: jay-flowers
category: pattern
created_at: 2026-12-20T18:05:15Z
identity: operational-documentation-20261220T180515-jay-flowers
tier: draft
as_of: "gh-hud@1b78e7df7203612847096fa8f5cbf242cedcc4d8"
---

In gh-hud, a behavior change that a README section documents must update that section in the same change. PR #507 flipped the Scaffold drift semantics (stale user-owned files now count as drift; a fix now refreshes them instead of leaving them alone) and documented the new manifest keys and the fleet rollout ordering constraint in the CHANGELOG only — leaving the README's Scaffold drift section stating the opposite of the code, and the toolkit.toml reference (which documents the sibling `force` key) without the new keys. The CHANGELOG records the change; the README is the manual operators follow when editing the fleet-shared dotfiles manifest. Grep the README for every sentence naming the behavior you change and update it with the change.
