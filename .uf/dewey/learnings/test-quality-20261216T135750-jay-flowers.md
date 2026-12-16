---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-16T13:57:50Z
identity: test-quality-20261216T135750-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@dea963dbcddfdc3affbfe1bbabbb3a76eacf8424"
---

A package-level TTL cache (roleCache + roleMu + roleTTL in gh-hud's internal/model/reviewask.go) makes its lookup's contract untestable three ways at once: the TTL cannot be aged without sleeping (no time seam), a test that warms the cache leaks state into every other test in the package (CI runs go test -race -shuffle=on, so order is not stable), and the cache-hit path cannot be asserted without mutating package internals from inside the package's own test file. The fix mirrors the repo's own runFn injection in gh.Client: make the cache a small struct holding the map, a now func() time.Time, and the TTL — constructed per fetch or passed as a parameter — so hit, miss, and expiry become ordinary table rows. Package-level mutable state added "because it's just a cache" is a test-isolation defect the moment the first test touches the function that owns it.
