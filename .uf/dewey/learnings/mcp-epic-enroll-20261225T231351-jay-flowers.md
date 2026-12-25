---
tag: mcp-epic-enroll
author: jay-flowers
category: pattern
created_at: 2026-12-25T23:13:51Z
identity: mcp-epic-enroll-20261225T231351-jay-flowers
tier: draft
as_of: "gh-hud@4d227664dc2271e6c1787b3c1d16a905fcfec46d"
evidence:
  - "cmd/gh-hud/mcp.go"
  - "cmd/gh-hud/mcp_test.go"
  - "dewey:correlation 3d767236-8b10-4963-95b1-5128af8823eb"
---

MCP epic enroll tool tests demonstrate strong fail-closed pattern: validate before hub call, surface hub refusal naming ref, and resolve post-enroll state from snapshot without polling; repeating enrollment is mapped to success with already_enrolled flag rather than error, keeping idempotency testable. (Proposed by divisor-gaze-testing during the add-hud-epic-enroll-tool code review, issue #916.)
