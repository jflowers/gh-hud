---
tag: golangci-lint
author: jay-flowers
category: gotcha
created_at: 2026-12-30T17:07:42Z
identity: golangci-lint-20261230T170742-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - "dewey:internal/dispatch/herdr.go"
  - "dewey:.golangci.yml"
---

golangci-lint 2.15.0 rejects numeric gosec nolint comments: `//nolint:G702` fails with "unknown linters" (G702 is a rule code, not a linter name). The working per-line suppression form is `//nolint:gosec // G702: <why the argv-reaches-exec-as-separate-strings pattern is a false positive>` — linter name in the directive, the rule number only in the explanatory comment. Prefer narrowing a global .golangci.yml gosec exclusion to per-line nolint annotations rather than keeping the global exclude, so real G702 regressions elsewhere still surface.
