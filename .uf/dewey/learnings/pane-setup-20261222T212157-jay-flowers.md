---
tag: pane-setup
author: jay-flowers
category: gotcha
created_at: 2026-12-22T21:21:57Z
identity: pane-setup-20261222T212157-jay-flowers
tier: draft
as_of: "gh-hud@cf7c0b6e57f710117e7c0db98c199d35e8098eca"
---

In gh-hud, everything paneSetup composes (permissions export, headless-question vars, supervisor mode, agent-env load, OPENCODE_CONFIG_CONTENT instructions array) is typed into the herdr pane as one line before the shell is up, so the whole line must fit the 1024-byte tty input buffer. When it doesn't, the failure is an opaque 15s pane wait-output timeout in herdrPaneReady, not a length error. TestPaneSetupBot (internal/dispatch/identity_test.go) guards the worst variant (bot + org rules + ripwire arm) under 1000 bytes using the longest real mise install path seen; any new pane segment — and any machine whose home/install path is longer than that fixture — needs the bound re-checked at composition time, not just in the test.
