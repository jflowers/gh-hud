---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T23:23:42Z
identity: test-coverage-20261222T232342-jay-flowers
tier: draft
as_of: "gh-hud@5a3eeb1abc11cd12718e6993507b8ed768e0e78a"
---

In gh-hud's dispatch tests, a fake-transport knob that fails a whole transport (fakeSSH exits 255 on any non-empty GH_HUD_TEST_SSH_FAIL) cannot reach a guard that shares the transport with an earlier preflight in the same call sequence: dispatchCore runs leanReadyOn's ssh auth check (dispatch.go:1040) before dispatchLeanRemote's WriteScript (lean.go:223), so a blanket knob set before DispatchIn refuses at the auth gate and never reaches the launcher write. Granular knob values keyed to a marker unique to the target call fix this — WriteScript is the only base64-bearing ssh command in the launch path (the machine-scan script runs only via remoteIndex, which dispatchCore never calls), so a "write" value failing only *base64* commands reaches exactly that guard — with the check placed after the fake's option-skipping shift, where the command string is $1, and blanket semantics preserved for every other value. The same gap arises symmetrically when a guard's fake arm cannot fail at all (fakeLeanHerdr's "status server" arm unconditionally echoes running, and herdrRunText execs the local fake binary rather than ssh): the guard is deletion-green until the arm grows its own knob. A launch-failure table whose comment promises "every leg" must enumerate every pre-record guard in the sequence — preflight, transport write, each CLI leg — not just every leg the existing knobs can reach; otherwise removing an error check keeps the suite green while the failure degrades into a slow downstream timeout with a misleading message.
