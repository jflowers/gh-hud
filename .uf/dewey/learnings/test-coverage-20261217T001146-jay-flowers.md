---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-17T00:11:46Z
identity: test-coverage-20261217T001146-jay-flowers
tier: draft
as_of: "gh-hud@b576462299a79592b6415938f0052d3f2a716730"
---

In table-driven diff-predicate tests, a diff builder that always emits `@@ -1,N` with the full pre-image as context silently excludes the HEAD-fallback half of an attribution walk from coverage. git shows only 3 context lines around a change, so once a YAML list block holds 3+ entries, appending an entry pushes the block's mapping key outside the hunk and forces the committed-content fallback in production. Cover the fallback explicitly: oldStart>1 fixtures with entry-only context, key-in-HEAD-only variants, multi-hunk headers with per-hunk oldStart, and the fail-closed branches (HEAD unavailable mid-walk, walk reaching the file start) — and run the same corpus through every twin implementation (Go and awk) so fallback parity is enforced, not just the in-hunk walk.
