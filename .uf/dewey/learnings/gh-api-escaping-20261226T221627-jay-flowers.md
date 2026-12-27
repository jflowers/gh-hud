---
tag: gh-api-escaping
author: jay-flowers
category: pattern
created_at: 2026-12-26T22:16:27Z
identity: gh-api-escaping-20261226T221627-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@8013769c4c6ad3cd79f680795c086d460d47e809"
evidence:
  - "gh probe: GH_DEBUG=api GET repos/jflowers/gh-hud/git/refs/heads/opsx%2Flean-verify-process-identity → HTTP 200, identical ref+sha (8013769c) as the literal-slash form; request line carried %2F unchanged, never %252F"
  - "gh probe: GET repos/jflowers/gh-hud/git/refs/heads/opsx%2F..%2Fmain → HTTP 404 while heads/main → 200 (sha f7dc62b8): no dot-segment normalization after %2F decode"
  - "gh-hud: internal/releases/run.go dropBranch doc comment (probe record, change escape-deferred-delete-ref)"
  - "gh-hud: internal/gh/client.go REST (line 127) and Delete (line 246) both hand the path to gh api as a single exec argument"
  - "gh-hud: internal/releases/plan.go semverTags regex blocks slashes in tags; p.Branch is always the default branch"
---

gh api (v2.105.0) does not re-encode percent escapes in the REST path argument, and api.github.com decodes %2F before routing git/refs paths — verified read-only, never destructively. Probe: GET repos/jflowers/gh-hud/git/refs/heads/opsx%2Flean-verify-process-identity and its literal-slash form both answered 200 with the identical ref and SHA (8013769c), and GH_DEBUG=api showed the request line carrying %2F unchanged (never %252F). The decoded value is then looked up as ONE ref name, not re-split for routing: opsx%2F..%2Fmain 404'd while heads/main returned 200, so an encoded dot-segment cannot traverse out of heads/. Consequences: (1) url.PathEscape at the interpolation boundary is wire-safe through gh.Client's wrapper (REST and Delete pass the path as a single exec argument, no shell); only GET was probed since a DELETE against a real ref is destructive. (2) The escaped paths elsewhere in gh-hud's releases package never carry a slash in practice — compare's branch is the default branch (plan.go:234), tags pass the semverTag regex, commits are SHAs — so a live probe, not production inference, is the only real %2F evidence (escape-deferred-delete-ref design.md double-encoding risk, task 1.2). (3) The same behavior is expected for the ForceRef follow-up (design D4), which still interpolates branch unescaped.
