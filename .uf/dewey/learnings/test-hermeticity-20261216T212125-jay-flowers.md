---
tag: test-hermeticity
author: jay-flowers
category: gotcha
created_at: 2026-12-16T21:21:25Z
identity: test-hermeticity-20261216T212125-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
evidence:
  - ".uf/artifacts/dispatch/47b51455-2b1b-4742-ba0b-13f59f4db578.json"
  - "internal/dispatch/siblingchurn_script_test.go"
validity: "current"
---

A Go test that parity-checks a shell-embedded awk program must replicate the script's exact invocation environment, not just its inputs. gh-hud's restoreSiblingScript pins LC_ALL=C around the embedded sibling-churn awk program because its ord[] byte table (for (b = 0; b < 256; b++) ord[sprintf("%c", b)] = b) and byte-wise substr walks are locale-sensitive: under a UTF-8 locale gawk operates on characters, not bytes, so ord lookups and the hand-rolled UTF-8 decode change meaning. The parity harness runAwkPredicate invoked bare `awk` with the inherited environment, so the test exercised different semantics than every production invocation; the ASCII-only corpus happened to agree across modes, hiding the divergence. Pin the environment (cmd.Env = append(os.Environ(), "LC_ALL=C") — later entries win in exec) and include a valid multibyte-UTF-8 scalar case so byte-mode semantics are locked in the test exactly as production runs it.
