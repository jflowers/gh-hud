---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-23T21:08:28Z
identity: test-quality-20261223T210828-jay-flowers
tier: draft
as_of: "gh-hud@aed482049f229a85a0421d27d193aef28f31b20e"
---

A shell-script fake of an external binary changes the signal semantics under test: a script drops a SIGTERM that lands while its interpreter is starting up, so a stop delivered "before the child starts" never reaches the fake the way it would a native binary. And a symlink to sleep is not a fix where sleep is part of a multicall coreutils (Ubuntu 26.04): it won't run under another name. The robust stand-in is the test binary itself: TestMain dispatches on filepath.Base(os.Args[0]) and runs a native sleep when the binary is invoked under the fake name (a symlink to the test binary placed on PATH), giving the real signal disposition with no wrapper. Used by gh-hud internal/lean's nativeClaude for TestLauncher_StopBeforeClaudeStarts.
