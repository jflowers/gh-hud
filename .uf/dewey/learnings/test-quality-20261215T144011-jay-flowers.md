---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-15T14:40:11Z
identity: test-quality-20261215T144011-jay-flowers
tier: draft
as_of: "gh-hud@38509847661b1e6d28a3e866ff5561eaa1193a53"
---

A client stub that ignores the request it stubs leaves the request contract unpinned. gh-hud's reviewPostedQuery gained headRefOid, state, url, and commit { oid } fields, but the new ghQuery test stubs unmarshaled canned answers without inspecting the query string — dropping a field from the query keeps every stub green while standing() matches nothing in production (fail-closed, silent). Assert the request text with strings.Contains as TestCheckReviewPosted (reviewposted_test.go:65) and fixQuery (fullsend_gate_test.go:364) do; this is the same failure class as learning/test-coverage-20261214T195248-jay-flowers (hand-fed stubs leave wiring unguarded with a green suite).
