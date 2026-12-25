---
tag: testing
author: jay-flowers
category: pattern
created_at: 2026-12-25T19:30:25Z
identity: testing-20261225T193025-jay-flowers
tier: draft
as_of: "gh-hud@3751e6253a704e43f6e58987495582b65c35cb3f"
---

Pin GitHub ref-name boundaries with literal byte counts rather than deriving from the constant: constructing the maximal 242-byte tag + 13-byte prefix = 255-byte branch and the 256-byte overflow in the test catches off-by-one errors that a derived calculation would mask (internal/releases/cut_test.go TestReleaseBranch, walk_test.go TestCut_TakesATagUpToTheRefLimit).
