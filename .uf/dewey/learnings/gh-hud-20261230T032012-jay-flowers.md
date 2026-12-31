---
tag: gh-hud
author: jay-flowers
category: gotcha
created_at: 2026-12-30T03:20:12Z
identity: gh-hud-20261230T032012-jay-flowers
tier: draft
as_of: "gh-hud@25111fdc"
evidence:
  - "learning/preflight-20261215T225050-jay-flowers (local lint noise is pre-existing, not branch-caused)"
  - "Makefile:22 (make lint)"
  - "make ci output 2026-12-29: write $WORK/b294/_pkg$.a: disk quota exceeded"
---

On jflowers' machine, gh-hud's `make ci` (and any local golangci-lint/go test run) can fail with "compile: writing output: write $WORK/bNNN/_pkg_.a: disk quota exceeded" even though the root filesystem has hundreds of GB free — Go compile work dirs land in TMPDIR, and /tmp is a tmpfs with a ~6GB per-user quota shared across all concurrent agent sessions (stale /tmp/opencode worktrees, prompts, dispatch artifacts, and other projects' go-build dirs accumulate there). Diagnose with `quota -s` and `du -sh /tmp/*`. Two-part fix that preserves the checks' semantics: (1) delete only /tmp/opencode items older than 48h (`find /tmp/opencode -mindepth 1 -maxdepth 1 -mtime +0`) — check mtimes and `ps` first, since concurrent sessions actively use today-touched dirs and live go-build work dirs; (2) run the checks with TMPDIR relocated to the root filesystem (`TMPDIR="$HOME/.cache/ci-tmp" make ci`). The failure is environmental, never a code finding: confirm the same error reproduces outside your change before classifying it branch-caused.
