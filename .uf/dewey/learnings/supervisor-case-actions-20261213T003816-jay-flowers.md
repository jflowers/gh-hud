---
tag: supervisor-case-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-13T00:38:16Z
identity: supervisor-case-actions-20261213T003816-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
---

GitHub API error handling for supervisor case actions requires distinguishing transport failures (5xx, timeout, malformed body) from stable non-transient conditions like RerunCheck zero-match ("no failed job in last N runs"). The initial classifyGHError only looked for HTTP status codes, so zero-match errors were misclassified as retryable transport failures, causing infinite re-tap loops. The fix is to return dedicated sentinels for non-transient outcomes before reaching the transport classifier, and ensure the generic retry hint branch is only for truly retryable failures.
