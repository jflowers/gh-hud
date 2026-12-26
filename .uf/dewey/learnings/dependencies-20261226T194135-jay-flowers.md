---
tag: dependencies
author: jay-flowers
category: decision
created_at: 2026-12-26T19:41:35Z
identity: dependencies-20261226T194135-jay-flowers
tier: draft
as_of: "gh-hud@c0fa4ce842129f50e6bb96113f035b4cd0490cdc"
---

Promoting github.com/google/go-cmp from an indirect to a direct go.mod require, when _test.go files import cmp.Diff, is the go mod tidy-correct output and is dependency-health neutral: the module was already pinned in go.sum (both module and go.mod hashes), the version stays a pinned tag (v0.7.0), test-only imports keep it out of the shipped binary, and it stays inside the existing vuln-check surface. The go pack's TC-001 ("standard library testing only; do not import testify, gomega, or any external assertion library") targets assertion frameworks that replace t.Errorf — cmp.Diff is a diff helper the tests still pair with t.Errorf, and gh-hud's gaze tooling explicitly maps cmp.Diff to a function's contract. Whether that distinction satisfies TC-001 for a repo's first direct go-cmp use is a testing-convention call for the Tester persona, not a dependency-health defect.
