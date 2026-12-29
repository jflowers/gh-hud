---
tag: state-files
author: jay-flowers
category: gotcha
created_at: 2026-12-29T06:13:50Z
identity: state-files-20261229T061350-jay-flowers
tier: draft
as_of: "gh-hud@1f61ac16e317a9c98c2ad5e9ba872ed3f08b8394"
evidence:
  - "dewey:internal/atomicfile/atomicfile.go"
  - "dewey:internal/dispatch/decision_log.go:1507"
---

Temp+rename without fsync leaves a power-loss/OS-crash window where the renamed file surfaces empty or partial — and the loss is silent when an empty state file reads as a fresh one. In gh-hud, internal/atomicfile/atomicfile.Write (os.WriteFile + os.Rename, no Sync) backs every state-file rewrite, while the decision log's append path fsyncs explicitly, so the two write paths of the same file hold different durability promises. A log whose value is durability should fsync the temp file (and ideally the directory) before the rename; ext4's auto_da_alloc masks the hazard on rename-over, but XFS and APFS do not guarantee it.
