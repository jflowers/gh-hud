---
tag: documentation-accuracy
author: jay-flowers
category: gotcha
created_at: 2026-12-20T04:02:51Z
identity: documentation-accuracy-20261220T040251-jay-flowers
tier: draft
as_of: "gh-hud@13ce5fdcdc3b5303faacf7d5022d71b3cf10ef9b"
---

A CHANGELOG claim of the form "shows under the machine in every client" written from the wire contract is not evidence of client renders. gh-hud PR #530's ansible_note round-trips on the wire (TestFleetAnsibleNoteRoundTrip) but only the Go TUI and hud_rollout render it; the Android and macOS row models map the sibling field drainWhy and nothing else, so the new field rides the protobuf unused. Before writing "every client", grep each client's row-model mapping for the sibling field — where the sibling maps and the new field doesn't, the claim overreaches and no test can back it. Constitution III's evidence rule (quality claims backed by reproducible evidence) applies to release notes too.
