---
tag: fleet-rollout
author: jay-flowers
category: gotcha
created_at: 2026-12-24T18:39:31Z
identity: fleet-rollout-20261224T183931-jay-flowers
tier: draft
as_of: "gh-hud@7921c95c2f090ff40911cc032de9a3b36bc3a0c6"
---

In gh-hud's fleet, a safety detector keyed on a hardcoded path into another repo fails open when that path disappears, and the failure is silent. The static-IP hold reads the dotfiles inventory at the const path "ansible/inventory.yml" and classifies a 404 as "no static IPs" (return nil, nil) while an early exit skips detection whenever the compare's changed-files list lacks that exact path. Rename the inventory upstream and the detector goes blind in both directions — inside the range (renamed file no longer matches the const) and after it (both refs 404, both maps empty, no hold) — so the next static-IP change applies over ssh, the exact harm the feature prevents. This sits next to an otherwise fail-closed posture: unreadable inventory, compare errors, and truncated comparisons all hold. When a detection contract points into a sibling repo, absence-at-the-path must be distinguished from nothing-to-detect: hold or notify once when the armed detector cannot find its input, or make the path explicit configuration so an upstream rename surfaces as a config decision instead of a silent blind spot.
