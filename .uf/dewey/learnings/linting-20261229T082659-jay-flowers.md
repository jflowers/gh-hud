---
tag: linting
author: jay-flowers
category: gotcha
created_at: 2026-12-29T08:26:59Z
identity: linting-20261229T082659-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
evidence:
  - "internal/dispatch/supervisor_claude_fail_test.go:100"
  - "internal/dispatch/queue_test.go:614"
---

In gh-hud, golangci-lint's revive error-strings rule fires on test fixtures that deliberately quote an external tool's stderr verbatim — e.g. errors.New("You've hit a rate limit. It will reset at 2026-12-29T10:30:00+01:00.") reproducing the Claude CLI's own capitalized message. The fixture's fidelity to the real CLI output is the point of the test, so the fix is a targeted directive on the line, not rewording the fixture: //nolint:revive // the Claude CLI's own stderr text, quoted verbatim as a fixture — matching the repo's existing precedent at internal/dispatch/queue_test.go:614. When the soft-gate lint check flags a branch-caused error-strings violation inside a *_test.go file, check whether the string is a quoted external-tool fixture before "fixing" the capitalization.
