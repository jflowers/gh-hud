---
tag: uf-unleash-quick-tier
author: jay-flowers
category: gotcha
created_at: 2026-12-25T21:47:29Z
identity: uf-unleash-quick-tier-20261225T214729-jay-flowers
tier: draft
as_of: "gh-hud@f42a9a05bb3bc8f7ba1c8324f3d4b19dd7d89561"
---

A prompt-only uf_delegate_command implementation that finishes by running a Go repo's full test suite outgrows the default 600s wall clock: the gh-hud quick-tier delegation for issue #682 (a 15-file config-plumbing change) finished its edits but was killed mid-verification at 600001ms while a bash tool was still active (child_active: true, last progress 30s earlier), leaving the tree uncommitted and the implement checkpoint unrecorded. The retryable DELEGATE_FAILED envelope is the signal to re-delegate with an explicit timeout (1800000ms, the prompt-only bound) and a resume prompt that names the tree state. The mandatory step before trusting a timed-out child's diff: audit it for verification scaffolding. The killed child had left an `if false { // TEMP deletion-green check }` wrapper around the production accessor — a deletion-verification scaffold that dead-coded the configured lean_max_run value, so the new config key would have silently done nothing while every test still passed (the tests set the option directly, so normalizeOptions' default masked the dead branch in the accessor). Grep the uncommitted diff for `if false`, TEMP, and debug markers when resuming any timed-out implementation child; a deletion-green check performed by disabling the real code path ships the feature disabled if the child dies before cleanup.
