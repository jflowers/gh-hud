---
tag: ci-cd
author: jay-flowers
category: pattern
created_at: 2026-12-31T03:02:29Z
identity: ci-cd-20261231T030229-jay-flowers
tier: draft
as_of: "gh-hud@7f0e7177e40e91f8ad3e0e221ddd789808483414"
evidence:
  - ".uf/artifacts/dispatch/9fc58e4e-a69c-4add-a01d-94b5ed8fbd5d.json"
  - ".github/workflows/ci.yml"
---

A CI staging step that restores a checksum-pinned artifact from actions/cache and re-verifies on every run is fail-closed but not self-healing: a corrupted cache entry under an unchanged key fails every run until the entry is evicted or the pin is bumped. On checksum mismatch after a cache hit, delete the cached file and re-download once before failing — the verify-before-execute invariant is preserved (a mismatching artifact still never executes) and the rare corruption no longer needs a manual cache eviction. Pair any download bound you enforce (size, retries) with a wall-clock bound (--max-time), or a stalled connection reports as a job-timeout kill rather than a download failure an operator can act on. Seen in gh-hud's ci.yml opencode v2 pin staging (gh-hud's jobs cap at 15 minutes, so the stall is bounded either way).
