---
tag: error-recovery
author: jay-flowers
category: pattern
created_at: 2026-12-20T21:50:15Z
identity: error-recovery-20261220T215015-jay-flowers
tier: draft
as_of: "gh-hud@bb19dea37062a97eaa6ed9e11109ed7df71985dc"
---

A retryable comment-then-close sequence against a GitHub issue is idempotent only if the retry cannot re-post the comment: closing is self-guarding (re-check the issue's state) but commenting is not. Close first and comment afterward, or detect the existing comment before posting, and space retries (every Nth pass, or with backoff) so a persistent failure such as a secondary rate limit cannot post one duplicate comment per auto pass.
