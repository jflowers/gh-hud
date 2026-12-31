---
tag: gh-hud
author: jay-flowers
category: gotcha
created_at: 2026-12-30T05:29:33Z
identity: gh-hud-20261230T052933-jay-flowers
tier: draft
as_of: "gh-hud@b2be4640"
evidence:
  - "internal/config/config.go (decodeSupervisorObjectionWindow, decodeSupervisorDelegate, decodeDispatchScalar)"
  - "BurntSushi/toml v1.6.0 decode.go:476-489 (unifyInt: a time.Duration field takes a TOML integer as nanoseconds, a TOML string via time.ParseDuration)"
  - "specs/259-delegate-decisions-by-kind/data-model.md DelegationConfig.objection_window (FR-010)"
---

BurntSushi/toml (v1.6.0) decodes a TOML integer into a `time.Duration` struct field as nanoseconds and a TOML string via `time.ParseDuration`, so a duration-typed config key fails open twice: a bare `objection_window = 4` that meant hours silently loads as a 4-nanosecond window (an instant elapse that applies the plan with no objection hold), and `"0s"`/`"-1h"` parse cleanly past any >0 bound the reflection decode never checks. gh-hud's fix shape (decodeSupervisorObjectionWindow, spec 259 T014): a pre-decode probe that runs before `toml.Decode(data, cfg)`, requires the key's TOML type to be `"String"`, parses it, and enforces the bound, failing Load in the config package's own error voice (`supervisor objection_window = 4: want a duration string, like "4h"` — note `%q` does not call `Stringer`, so never `%q` a time.Duration; and `DefaultObjectionWindow.String()` renders "4h0m0s", not "4h", so write the canonical TOML example as a literal). Keep the field's real `toml:` tag — the reflection decode still lands values that pass the probe — rather than flipping to `toml:"-"`, which would land the key in Undecoded() and force unknown-key-exclusion machinery like isSupervisorTableKey. Match decodeDispatchScalar's precedent instead: this repo's TOML durations are quoted strings only, so every duration key in one config file behaves the same way.
