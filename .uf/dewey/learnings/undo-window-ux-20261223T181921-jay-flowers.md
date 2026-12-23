---
tag: undo-window-ux
author: jay-flowers
category: pattern
created_at: 2026-12-23T18:19:21Z
identity: undo-window-ux-20261223T181921-jay-flowers
tier: draft
as_of: "gh-hud@c31d31c110483d7db8112580c2cfa523771a87ef"
---

When a client offers Undo for a server-side time window (gh-hud's ~5-second case-action undo window), size the client's affordance to the window and treat a post-window undo as an ordinary handled failure. The Mac app auto-dismisses the undo notice after 5s (ItemCommands.say: Task.sleep(undo == nil ? 8 : 5 seconds), commented against the hub's ~5s window) and cancelPendingAction's non-"cancelled" status renders as a bad notice, not an error — the hub's audit trail still records the outcome. The RPC client split matters: executeCaseAction goes through the slow client (180s nudgeTimeout, because the hub re-validates case facts and does GitHub I/O before the side effect) while cancelPendingAction uses the fast 15s command client so the cancel can always beat the window.
