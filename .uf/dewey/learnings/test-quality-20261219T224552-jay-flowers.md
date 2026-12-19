---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-19T22:45:52Z
identity: test-quality-20261219T224552-jay-flowers
tier: draft
as_of: "gh-hud@3f76966406a6f6262f6651838facef56d1af98f1"
---

When a PR adds a serialized, displayed field and fans it out across rendering surfaces — TUI loop, CLI printer, protobuf convert in both directions, persisted state JSON — enumerate the fan-out sites from the diff and extend each site's existing mirror test with a fixture row; a field wired into N surfaces with zero round-trip pins can be reverted surface-by-surface with the entire suite green. In gh-hud PR #507, ToolkitDrift.accepted reached hub.proto field 16, toolkitToPB/toolkitFromPB (a conversion seam with no direct tests), the TUI drift list with its own cap line, the CLI printDrift (whose mirror test TestPrintDrift already pinned the sibling Stale line and was left unextended), and the toolkit.json state file (whose restart test asserts only record count and timestamp) — only in-memory struct assertions existed. This extends the call-site pinning pattern from predicates to field fan-out: for each site, either a fixture row in the site's mirror test or an explicit round-trip through that serialization boundary.
