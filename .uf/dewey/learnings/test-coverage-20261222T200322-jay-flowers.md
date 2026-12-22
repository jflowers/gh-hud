---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-22T20:03:22Z
identity: test-coverage-20261222T200322-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

In gh-hud, a reflection-filled roundTrip test (internal/api/convert_test.go) cannot pin arithmetic enum mappings: EventToPB and EventFromPB apply symmetric offsets (+1/-1 between hub's iota-based AlertType/EventKind and the 1-based proto enums), so any consistent-but-wrong offset, or a hub const inserted out of positional order with the proto enum, round-trips cleanly and every test stays green while clients receive mislabeled alerts. When a diff extends such a paired enum (PR #710 added hub AlertToolkit and proto ALERT_TYPE_TOOLKIT = 9), add an explicit value-pair assertion at the conversion — e.g. EventToPB(hub.Event{Kind: hub.EventAlert, Alert: &amp;hub.Alert{Type: hub.AlertToolkit}}).GetAlert().GetType() == int32(pb.AlertType_ALERT_TYPE_TOOLKIT), or a table over all hub-to-proto pairs — so the two files' ordering invariant is machine-checked instead of comment-checked.
