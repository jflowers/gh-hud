---
tag: supervisor-case-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-13T09:06:02Z
identity: supervisor-case-actions-20261213T090602-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "dewey:internal/ui/view.go"
  - "dewey:internal/ui/plan.go"
  - "dewey:internal/ui/view_test.go"
  - "dewey:internal/ui/plan_test.go"
  - "dewey:specs/001-supervisor-case-actions/spec.md"
---

In gh-hud's TUI (internal/ui), Decision.Options has never rendered anywhere — not pre-#322 (verified at HEAD c9a8327) and not in the #322 tree. The readable text a decided escalate case shows is the one-line status via caseStatus/caseReason: "escalated: " + strings.Join(strings.Fields(d.Summary), " ") (plan.go), plus the dim proposal-summary line. Spec 001-supervisor-case-actions acknowledges this in its References as the pre-existing "Decision.options rendering gap on Android CaseRow, TUI caseLines, and MCP hud_cases" — task briefs presuming an "options: prose list on the case card" are wrong, so pins for US5/SC-005 must assert absence of affordances (zero "[N]" lines, digit unclaimed), not presence of options text. Every interactive affordance derives exclusively from Decision.Actions: actionKeyLines/caseActionForKey/actionCaseFor/anyCaseActions (view.go) gate on len(Actions)==0; caseActionPRs (plan.go) drives the "(#N)" scope suffix; model.CaseCardScope (item.go) keeps the count-only line when no action names PRs. The pin TestPlanCaseCard_OptionsOnlyDecisionDrawsNoKeybinds (view_test.go, T054) — an options-only escalate with structural suggestions — bites a render-from-options mutation (verified by temporarily deriving actionKeyLines entries from Options: test failed with the option strings drawn as "[1] ... [2] ..." and passed after byte-exact restore). Android core/CaseRow.kt mirrors this: its Action list comes only from c.decision.actionsList (:58, chips at PlanScreen.kt:301-307); the row has no options member, and options exist only in generated proto DSL. macOS GHHudKit Plan.swift CaseRow likewise renders summary only.
