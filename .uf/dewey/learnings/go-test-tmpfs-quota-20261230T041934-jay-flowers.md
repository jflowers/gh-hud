---
tag: go-test-tmpfs-quota
author: jay-flowers
category: gotcha
created_at: 2026-12-30T04:19:34Z
identity: go-test-tmpfs-quota-20261230T041934-jay-flowers
tier: draft
as_of: "gh-hud@da45b7fe9a91161f9e774662d72cf2834cb7e1df"
---

On this workstation /tmp is a RAM-backed tmpfs with a per-user quota (~6 GB), and `go test` links its test binaries there, so a full gh-hud suite run fails at the LINK step with "mapping output file failed: disk quota exceeded" — usually on the biggest binaries (cmd/gh-hud.test, internal/api.test) while every package that did run passes. It looks like a build failure but is pure environment. Run go test with GOTMPDIR pointed at the root filesystem (e.g. GOTMPDIR=/var/tmp/gotmp-gh-hud; ~/.cache is blocked by the opencode permission rules, /var/tmp/** is allowed). The failure classifies as environmental — no baseline worktree or code fix is warranted. Related: stale detached worktrees under /tmp/opencode (wt-* from interrupted child sessions) eat the same quota and can hold abandoned debug edits — verify the edits duplicate already-committed work before removing them with git worktree remove --force.
