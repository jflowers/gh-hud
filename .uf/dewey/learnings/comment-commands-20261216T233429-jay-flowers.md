---
tag: comment-commands
author: jay-flowers
category: pattern
created_at: 2026-12-16T23:34:29Z
identity: comment-commands-20261216T233429-jay-flowers
tier: draft
as_of: "gh-hud@f85776abd30f561a0724eb5a36265438722ed8a9"
---

gh-hud gates comment-command applicability in three independent places: commentChoices (offering), commentRulesFor (ExplainItem display), and PostComment (refusal errors). PR #423 fixed a drift where ExplainItem listed out-of-scope commands that choices and enforcement already excluded. Any future change to CommentConfig applicability (a new dimension like labels or branch patterns) must be applied at all three sites; a miss at one site compiles green and shows the user a command that cannot post, or hides one that could.
