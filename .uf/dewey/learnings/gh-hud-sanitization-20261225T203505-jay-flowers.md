---
tag: gh-hud-sanitization
author: jay-flowers
category: gotcha
created_at: 2026-12-25T20:35:05Z
identity: gh-hud-sanitization-20261225T203505-jay-flowers
tier: draft
as_of: "gh-hud@1bba75af0bef7283d623e4523334e87c4dc82634"
evidence:
  - "internal/releases/workflow.go"
  - "internal/releases/walk_test.go"
  - "gh-hud#851"
  - "https://github.com/jflowers/gh-hud/pull/771#discussion_r5039144528"
---

In gh-hud, text that comes from repo-controlled workflow files and lands in a one-line check Detail must be folded with strconv.Quote plus a width bound, not an ASCII-only control-character predicate. The ci_checks parse error in internal/releases/workflow.go (ciChecksOf, issue #851, branch quick/escape-ci-checks-parse-error, 2026-12-25) now goes through a oneLine helper: strconv.Quote escapes newlines, tabs, ANSI escapes and the Unicode controls that an r < 0x20 || r == 0x7f predicate misses — NEL U+0085, CSI U+009B, and the U+2028/U+2029 line and paragraph separators — and past 120 runes it cuts with an ellipsis, mirroring how shortSHA bounds repo-controlled SHAs and how AuditEcho quotes untrusted text. The surrounding quotes also show where gh-hud's words end and the foreign error begins. Go's stdlib json never puts raw control characters in its error text today (it escapes the offending character), so this is defense-in-depth against a non-contract — which is exactly why the quoting is unconditional and directly testable. Known follow-up: sanitizeLog in internal/releases/plan.go still uses the ASCII-only predicate and lets NEL and U+2028 through to walk log lines; it has its own spec scenario and was deliberately left out of #851.
