---
tag: preflight
author: jay-flowers
category: gotcha
created_at: 2026-12-15T22:50:50Z
identity: preflight-20261215T225050-jay-flowers
tier: draft
as_of: "gh-hud@f65c6c2a935ed6fc27bec8a39309d4f3e6deec12"
---

gh-hud's local pre-flight lint runs the golangci-lint on PATH (v2.16.0 on this machine) while .github/workflows/ci.yml pins GOLANGCI_LINT_VERSION v2.15.0, so a local /uf.unleash or /uf.review-council pre-flight can flag findings master's CI never sees. On quick/standing-changes-requested-pending-cases (2026-12-15) it was the unparam on cmd/gh-hud/main.go:329 — runServe's restartInto closure returning an unused bool. Establish the causality baseline in a detached worktree at the branch point before entering any fix loop: the finding reproduced identically at f65c6c2, classifying it pre-existing and keeping a two-line test change out of a pointless repair cycle. The Makefile's own comment ("lint uses the golangci-lint on your PATH") makes this drift expected — treat local-only lint noise as pre-existing until proven branch-caused.
