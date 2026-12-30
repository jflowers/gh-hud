---
tag: observability
author: jay-flowers
category: gotcha
created_at: 2026-12-29T22:49:31Z
identity: observability-20261229T224931-jay-flowers
tier: draft
as_of: "gh-hud@f1ab74738f0fe5e225af27c4f63d95179cea46aa"
---

When a fail-closed design folds multiple failure classes into one status (e.g. council reviewer seats marked "invalid" for both malformed replies and harness-prep failures that never asked anyone), the owner-visible summary inherits one reason word for both, misattributing environment failures to agent behavior and sending the operator to debug the wrong layer. Give each failure class its own reason word at the status level — the sanitized summary only names the word, so the word is the diagnosis.
