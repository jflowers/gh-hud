---
tag: mcp-testing
author: jay-flowers
category: pattern
created_at: 2026-12-25T22:39:22Z
identity: mcp-testing-20261225T223922-jay-flowers
tier: draft
as_of: "gh-hud@4d227664dc2271e6c1787b3c1d16a905fcfec46d"
evidence:
  - "dewey:cmd/gh-hud/mcp_test.go"
  - "dewey:internal/hub/hubtest/fake.go"
  - "dewey:internal/dispatch/epics.go"
  - "dewey:internal/dispatch/coord.go"
---

In gh-hud's MCP tool tests (cmd/gh-hud/mcp_test.go), hubtest.Fake returns f.Err verbatim from every command method (EnrollEpic included) while Snapshot() never fails, so a test pins the hub's exact refusal wording by setting f.Err to the dispatcher's own sentence (e.g. "acme/app#42 is already enrolled" from internal/dispatch/epics.go, "another gh-hud owns dispatch" from coord.go) — the text survives the Connect transport (api reply → toConnect → fromConnect) into the MCP tool error. A snapshot-fetch failure after a successful enrollment instead needs a test-local hubCaller wrapper whose Fetch always errors, served through mcpClient + lazyHub dial (the Fake's snapshot cannot fail). New hud_epic_enroll tests are named TestMCP_Enroll_* so both the change's `go test -run TestMCP.*Enroll` and task 3.1's `-run TestMCP_Enroll` filters match them.
