package dispatch

// Keeping every stealth overlay current. An overlay (<workspace>/.uf/<name>,
// the repo a checkout's top-level symlinks point into) used to move only
// when a dispatch's preflight ran in a checkout that links to it
// (overlaySyncScript). An overlay only a rarely dispatched checkout links
// to drifted: on 2026-11-30 every fullsend-ai*/.uf/agents on the hub and
// lap1 was 19 to 23 commits behind, while .uf/fullsend moved on every
// dispatch.
//
// Now each machine's upkeep sweep (the hub's and every worker's), at most
// once per upkeepEvery, walks <ghws root>/*/.uf/* (plain org dirs and
// instance workspaces alike) and, for every overlay that is its own git
// repo, follows overlaySyncScript's rules:
//
//   - puts Dewey's cache churn back (#156);
//   - leaves an overlay alone that has other uncommitted changes, is on a
//     branch other than its remote's default, has no upstream, can't
//     fetch, or has commits its upstream doesn't;
//   - otherwise fast-forwards it (git merge --ff-only), never pushing.
//
// It leaves alone the overlays a checkout with a live agent (or a dispatch
// in preflight) links to. It holds the machine's one slot, like every
// upkeep. mode "report" fetches and says what it would do. The outcome is
// the Workspaces row "overlays" of the machine (an Unmanaged row: not a
// checkout, never a dispatch target).

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// overlaysWorkspace is the Workspaces row that carries a machine's last
// overlay sync.
const overlaysWorkspace = "overlays"

// overlaysDir is the row's Dir (and its upkeep key): the overlays under
// root, as a glob.
func overlaysDir(root string) string {
	return strings.TrimRight(root, "/") + "/*/.uf/*"
}

// IsOverlays reports whether the row is a machine's overlay sync rather
// than a checkout or a removal of what isn't the fleet's.
func (h CheckoutHealth) IsOverlays() bool {
	return h.Unmanaged && h.Workspace == overlaysWorkspace
}

// overlaysScript fast-forwards (with report set, says it would) every
// overlay under root but those the checkouts in busy link to, printing
// tab-separated lines (paths relative to root):
//
//	OV seen <n>               overlays it found
//	OV did <what>             a change it made (would make)
//	OV left <path> <why>      an overlay it left as it is
//	OV err <msg>              nothing ran
func overlaysScript(root string, busy []string, report bool) string {
	dry := "0"
	if report {
		dry = "1"
	}
	var scan strings.Builder
	for _, b := range busy {
		scan.WriteString("( cd -- " + shellQuoteTilde(b) + " 2>/dev/null && {\n" + overlayScan + "\n} )\n")
	}
	return `cd -- ` + shellQuoteTilde(root) + ` || { echo 'OV err no ghws root'; exit 0; }
dry=` + dry + `
skip=$(
:
` + scan.String() + `)
seen=0
for o in */.uf/*/; do
  o=${o%/}
  [ -d "$o" ] || continue
  t=$(git -C "$o" rev-parse --show-toplevel 2>/dev/null) || continue
  [ "$t" = "$(cd -- "$o" && pwd -P)" ] || continue
  seen=$((seen + 1))
  if [ -n "$skip" ] && printf '%s\n' "$skip" | grep -qxF "$t"; then printf 'OV left\t%s\tin use by a run\n' "$o"; continue; fi
  if [ -n "$(git -C "$o" status --porcelain --untracked-files=all -- ` + deweyCacheDir + `)" ]; then
    [ "$dry" = 1 ] || { ` + restoreCacheScript(`-C "$o" `) + `; }
    printf "OV did restore Dewey's cache in %s\n" "$o"
  fi
  n=$(git -C "$o" status --porcelain --untracked-files=all | ` + churnGrep + ` | grep -c .)
  if [ "$n" -gt 0 ]; then printf 'OV left\t%s\t%s uncommitted\n' "$o" "$n"; continue; fi
  u=$(git -C "$o" rev-parse --abbrev-ref '@{u}' 2>/dev/null) || { printf 'OV left\t%s\tno upstream\n' "$o"; continue; }
  r=${u%%/*}
  git -C "$o" fetch -q "$r" 2>/dev/null || { printf 'OV left\t%s\tfetch %s failed\n' "$o" "$r"; continue; }
  def=$(git -C "$o" symbolic-ref -q --short "refs/remotes/$r/HEAD" 2>/dev/null); def=${def#"$r"/}
  if [ -z "$def" ]; then
    for c in main master; do
      if git -C "$o" rev-parse -q --verify "refs/remotes/$r/$c" >/dev/null; then def=$c; break; fi
    done
  fi
  cur=$(git -C "$o" branch --show-current)
  if [ -z "$def" ] || [ "$cur" != "$def" ]; then printf 'OV left\t%s\ton %s, not %s\n' "$o" "${cur:-a detached HEAD}" "${def:-a default branch}"; continue; fi
  ahead=$(git -C "$o" rev-list --count '@{u}..HEAD')
  if [ "$ahead" -gt 0 ]; then printf 'OV left\t%s\t%s unpushed commit(s)\n' "$o" "$ahead"; continue; fi
  behind=$(git -C "$o" rev-list --count 'HEAD..@{u}')
  [ "$behind" -gt 0 ] || continue
  if [ "$dry" = 1 ]; then printf 'OV did fast-forward %s by %s\n' "$o" "$behind"; continue; fi
  if out=$(git -C "$o" merge -q --ff-only '@{u}' 2>&1); then printf 'OV did fast-forward %s by %s\n' "$o" "$behind"
  else printf 'OV left\t%s\tfast-forward refused: %s\n' "$o" "$(printf '%s' "$out" | sed '/^[[:space:]]*$/d' | head -n 1)"; fi
done
printf 'OV seen\t%s\n' "$seen"
`
}

// parseOverlays reads overlaysScript's output into an upkeep result and
// the number of overlays it found.
func parseOverlays(out string, report bool) (UpkeepResult, int) {
	u := UpkeepResult{Report: report}
	seen := 0
	for _, line := range nonEmptyLines(out) {
		rest, ok := strings.CutPrefix(line, "OV ")
		if !ok {
			continue
		}
		f := strings.Split(rest, "\t")
		switch {
		case strings.HasPrefix(rest, "err "):
			u.Err = strings.TrimPrefix(rest, "err ")
		case strings.HasPrefix(rest, "did "):
			u.Did = append(u.Did, strings.TrimPrefix(rest, "did "))
		case f[0] == "left" && len(f) == 3:
			u.Left = append(u.Left, f[1]+": "+f[2])
		case f[0] == "seen" && len(f) == 2:
			seen, _ = strconv.Atoi(f[1])
		}
	}
	return u, seen
}

// syncAllOverlays keeps every overlay under m's ghws root current
// (overlaysScript) and records the outcome as the machine's overlays row,
// unless it found none. It runs with upkeep not off and the machine's
// slot free (an error wrapping errUpkeepSkipped otherwise).
func (d *Dispatcher) syncAllOverlays(ctx context.Context, m Machine) (UpkeepResult, error) {
	mode := d.o().Upkeep
	if mode == config.UpkeepOff {
		return UpkeepResult{}, fmt.Errorf("%w: upkeep is off", errUpkeepSkipped)
	}
	if m.GhwsRoot == "" {
		return UpkeepResult{}, fmt.Errorf("%w: no ghws root", errUpkeepSkipped)
	}
	key, dir := m.key(), overlaysDir(m.GhwsRoot)
	if err := d.takeUpkeepSlot(key, dir); err != nil {
		return UpkeepResult{}, fmt.Errorf("%w: %w", errUpkeepSkipped, err)
	}
	defer d.releaseUpkeepSlot(key, dir)
	report := mode != config.UpkeepAuto
	out, err := m.shell(ctx, overlaysScript(m.GhwsRoot, d.busyDirs(ctx, m, dir), report))
	u, seen := parseOverlays(out, report)
	u.At = time.Now()
	if err != nil && u.Err == "" {
		u.Err = err.Error()
	}
	if seen > 0 || u.Err != "" {
		d.recordUpkeep(key, dir, u)
	} else {
		d.noteOverlaysChecked(key, u.At)
	}
	if u.Err != "" {
		return u, errors.New(u.Err)
	}
	return u, nil
}

// busyDirs are m's checkouts with a live run or herdr agent in them, or
// a dispatch claiming them (all but own, the claim of the caller).
func (d *Dispatcher) busyDirs(ctx context.Context, m Machine, own string) []string {
	key := m.key()
	agents, _, err := herdrAgents(ctx, m)
	if err != nil {
		agents = nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(dir string) {
		if dir != "" && !seen[dir] {
			seen[dir] = true
			out = append(out, dir)
		}
	}
	for _, r := range d.snapshot() {
		if r.Machine == key && recordLive(r, agents) {
			add(r.Dir)
		}
	}
	for _, a := range agents {
		add(a.Cwd)
	}
	d.mu.Lock()
	for k := range d.claims {
		if dir, ok := strings.CutPrefix(k, "dir|"+key+"|"); ok && dir != own {
			add(dir)
		}
	}
	d.mu.Unlock()
	return out
}

// noteOverlaysChecked remembers, for this process only, that m's
// overlays were looked at and none were found, so the next sweep waits
// upkeepEvery like one that found some.
func (d *Dispatcher) noteOverlaysChecked(machine string, at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.overlaysChecked == nil {
		d.overlaysChecked = map[string]time.Time{}
	}
	d.overlaysChecked[machine] = at
}

// overlaysDue reports whether m's overlay sync is due: the last one is
// older than upkeepEvery.
func (d *Dispatcher) overlaysDue(m Machine, now time.Time) bool {
	if m.GhwsRoot == "" {
		return false
	}
	d.mu.Lock()
	at, ok := d.overlaysChecked[m.key()]
	d.mu.Unlock()
	if u, recorded := d.lastUpkeeps()[deweyBaseKey(m.key(), overlaysDir(m.GhwsRoot))]; recorded && (!ok || u.At.After(at)) {
		at, ok = u.At, true
	}
	return !ok || now.Sub(at) >= upkeepEvery
}

// overlayRows are the Workspaces rows carrying each machine's last
// overlay sync.
func (d *Dispatcher) overlayRows(machines []Machine, upkeeping map[string]string, upkeeps map[string]UpkeepResult) []CheckoutHealth {
	var out []CheckoutHealth
	for _, m := range machines {
		if m.GhwsRoot == "" {
			continue
		}
		h := CheckoutHealth{Machine: m.key(), Workspace: overlaysWorkspace, Dir: overlaysDir(m.GhwsRoot),
			Ahead: -1, Behind: -1, Unmanaged: true}
		if dir, ok := upkeeping[h.Machine]; ok && dir == h.Dir {
			h.Upkeeping = true
		}
		u, ok := upkeeps[deweyBaseKey(h.Machine, h.Dir)]
		if !ok && !h.Upkeeping {
			continue
		}
		if ok {
			h.LastUpkeep = &u
		}
		out = append(out, h)
	}
	return out
}
