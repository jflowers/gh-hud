---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-31T18:45:36Z
identity: ci-cd-20261231T184536-jay-flowers
tier: draft
as_of: "gh-hud@5ccab8b5acd52c70ca7671315019d8f6f379fc49"
---

A bash validation loop fed by process substitution — `while read ...; done < <(jq ...)` — can never fail on the producer's failure: set -euo pipefail does not see a process substitution's exit status, so a config file whose validated key is missing, null, or mistyped makes the loop read zero lines and the validation silently passes. Fail closed by checking the key's presence and type in a plain command substitution whose status set -e observes (e.g. `jq -e '(.fixtures | type) == "object"' "$PIN"`) before the loop. Seen in gh-hud PR #1136's dispatch-opencode download/verify step: a pin file without a `fixtures` key would skip the per-fixture SHA256 pre-download check with no signal (the Go-side glob cross-check still caught committed v2 fixtures, so the gap stayed latent).
