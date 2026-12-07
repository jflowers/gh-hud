package dispatch

// Upkeep installs a checkout's opencode plugin dependencies ahead of any
// dispatch. opencode installs .opencode/package.json's packages itself the
// first time it starts in a checkout, before its server answers; on a
// machine whose package cache is cold that took 88s, past the minute a
// dispatch gives one placement. The dispatch then closed the pane, the
// install never finished, and every retry started cold again: a new
// machine's fresh checkouts refused every dispatch for hours. Installed
// here, the first dispatch finds them ready.

// pluginsScript installs the opencode plugin dependencies of the checkout
// in dir when they're missing or older than .opencode/package.json (with
// report set, only says it would), printing upkeepScript's lines:
//
//	UK did install opencode plugins
//	UK left opencode plugins: <why>
//
// It prints nothing when there's nothing to do. .opencode/.gitignore (the
// toolkit's scaffold) keeps node_modules and the lock out of git status.
func pluginsScript(dir string, report bool) string {
	dry := "0"
	if report {
		dry = "1"
	}
	return `cd -- ` + shellQuoteTilde(dir) + `/.opencode 2>/dev/null || exit 0
[ -f package.json ] || exit 0
mark=node_modules/.package-lock.json
if [ -f "$mark" ] && [ ! package.json -nt "$mark" ]; then exit 0; fi
if [ ` + dry + ` = 1 ]; then echo 'UK did install opencode plugins'; exit 0; fi
command -v npm >/dev/null 2>&1 || { echo 'UK left opencode plugins: no npm'; exit 0; }
if out=$(npm install --no-audit --no-fund --loglevel=error 2>&1); then
  echo 'UK did install opencode plugins'
else
  printf 'UK left opencode plugins: npm install failed: %s\n' "$(printf '%s' "$out" | sed '/^[[:space:]]*$/d' | tail -n 1)"
fi
`
}
