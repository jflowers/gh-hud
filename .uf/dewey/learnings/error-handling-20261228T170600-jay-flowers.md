---
tag: error-handling
author: jay-flowers
category: pattern
created_at: 2026-12-28T17:06:00Z
identity: error-handling-20261228T170600-jay-flowers
tier: draft
as_of: "gh-hud@891673e384f2652fe7a99f0cfd3f9e22bf7fda0a"
---

Distinguish context cancellation from resource timeout by wrapping ctx.Err() with %w and a distinct message, and assert both exact error text and errors.Is unwrapping in tests; prior code returned identical "didn't start" errors for both cases making logs indistinguishable (leanPgid fix for #750).
