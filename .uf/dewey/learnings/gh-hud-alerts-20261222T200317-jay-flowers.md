---
tag: gh-hud-alerts
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:03:17Z
identity: gh-hud-alerts-20261222T200317-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

gh-hud: routing a subsystem's progress notifications through hub.post (as hub.ToolkitNotify does for the toolkit coordinator) instead of calling a direct OS notifier gives native-client mute (MuteNotifier) and multi-client event fan-out for free, and posts structured Alert{Type, Text} the apps can title and route (Links.paneForAlert). A direct notify.OSAScript call bypasses mute and subscribers, so the notification is credited to Script Editor while a native app is handling alerts.
