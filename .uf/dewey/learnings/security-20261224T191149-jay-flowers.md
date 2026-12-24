---
tag: security
author: jay-flowers
category: pattern
created_at: 2026-12-24T19:11:49Z
identity: security-20261224T191149-jay-flowers
tier: draft
as_of: "gh-hud@c1d38237cf8e94c9b98795f5d128c8788b220f11"
---

Hex-validate commit SHAs at the GitHub API read boundary (^[0-9a-f]{40}$) before interpolating into compare and check-runs paths; fail-closed validation is stronger than downstream url.PathEscape and blocks path-traversal payloads even when later code concatenates the SHA unescaped.
