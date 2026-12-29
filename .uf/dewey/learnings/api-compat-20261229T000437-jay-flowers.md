---
tag: api-compat
author: jay-flowers
category: pattern
created_at: 2026-12-29T00:04:37Z
identity: api-compat-20261229T000437-jay-flowers
tier: draft
as_of: "gh-hud@16643c715f672d3600cf8a74fe603ffe6ae670e8"
---

In gh-hud, internal/api's TestRoundTrip (convert_test.go) reflection-fills every exported model.Item field with a distinct non-zero value ("&lt;path&gt;-&lt;n&gt;" for strings) and diffs after a real proto round trip, so adding an Item field without its convert.go mapping fails CI naming the dropped field. The repo's four-things rule for a new API field (proto field, convert.go line, non-zero round-trip value, make proto) is therefore enforced mechanically by the test, not by review vigilance — a design that assumes an Item field is hub-internal plumbing will be corrected by CI the moment the field lands (PR #1048 design D6 records exactly this).
