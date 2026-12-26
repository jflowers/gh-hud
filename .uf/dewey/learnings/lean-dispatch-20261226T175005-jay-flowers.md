---
tag: lean-dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-26T17:50:05Z
identity: lean-dispatch-20261226T175005-jay-flowers
tier: draft
as_of: "gh-hud@ed11b34ce7a4af07c71da659de2cc7c81deb169e"
---

In gh-hud's dispatch package, a directory created in New() cannot be assumed to still exist when a run reaches the point of use: StateDir/logs vanished between dispatcher construction and the O_EXCL log-file open in dispatchLean, so the run failed with an opaque "create log: ... no such file or directory" that blamed the log file instead of the missing directory (issue #678, filed from the PR #657 council review). The fix pattern that landed: stat the directory immediately before the open, fail fast with fmt.Errorf("logs directory %s is missing: %w", ...) naming the missing path and wrapping the stat error, and join the log path from the checked directory so the error and the open provably reference the same path. Keep the guard narrow with errors.Is(err, os.ErrNotExist) so a regular file blocking the path (ENOTDIR) or permission errors keep the existing create-log error path. Future dispatch call sites that consume state created at construction should guard at the point of use and name the missing path in the error.
