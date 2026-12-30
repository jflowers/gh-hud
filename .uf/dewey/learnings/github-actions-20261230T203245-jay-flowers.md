---
tag: github-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-30T20:32:45Z
identity: github-actions-20261230T203245-jay-flowers
tier: draft
as_of: "gh-hud@10d346ee91a4afb2b5cfb075badd1b37d92c6873"
evidence:
  - ".uf/artifacts/dispatch/ff20334d-1fa1-4b4b-b6ea-ae5a43eee8dd.json"
  - "internal/dispatch/opencodev2_test.go"
  - ".github/workflows/ci.yml"
---

When a CI matrix leg downloads one of several version-controlled pinned artifacts, scope any in-test integrity check of the download to the leg's own pin: export the pin name beside the artifact path, and fail closed when the name is missing or unknown. An unscoped check that iterates every pin's checksum can never pass on any leg — one artifact cannot hash to two different checksums — and it fails only in CI, per-leg, after local runs (which skip the download check) passed green. This bit gh-hud PR #1136 (issue #1104): TestPinFixtureIntegrity validated the single OPENCODE_TARBALL download against BOTH pins' checksums, so each leg's cross-pin subtest was guaranteed red; OPENCODE_PIN scoping plus a fail-closed tarballPinError fixed it.
