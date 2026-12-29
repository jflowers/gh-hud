---
tag: dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-29T21:42:37Z
identity: dispatch-20261229T214237-jay-flowers
tier: draft
as_of: "gh-hud@6dcdf0fd26b6bff6f588eaad9dc9846cfb6aac47"
---

Epics mixing a checklist with prose failed because planEpic used one filtered list (mentioned minus sub-issues minus task-list) for two jobs — deciding whether to invoke the planner and which refs the planner may place. The fix splits the concerns: keep checklist issues in the allowed list and make the skip-planner check test whether every non-sub-issue mention is a checklist issue.
