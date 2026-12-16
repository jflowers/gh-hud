package dispatch

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jflowers/gh-hud/internal/ghws"
)

// CheckoutHealth is one checkout's fitness for a dispatch, as the
// Workspaces tab shows it: what preflight would refuse, plus what a
// cleanup would lose (commits on no remote, stashes).
type CheckoutHealth struct {
	Machine    string // "" = hub
	Workspace  string
	Repo       string
	Dir        string
	Branch     string   // checked out
	Default    string   // upstream default branch ("" unknown)
	Ahead      int      // local default branch vs upstream/<default>; -1 unknown
	Behind     int      // -1 unknown
	Dirty      []string // porcelain lines, untracked dewey learnings excluded
	Learnings  int      // untracked dewey learnings (the daily chore PR's)
	LocalOnly  []string // "branch\tn" for branches with commits on no remote
	Stashes    int
	Busy       string // ref of the live run in the checkout
	NoUpstream bool
	Err        string // the machine or checkout could not be read

	// Dewey index health (#132), from the teardown's check (deweyhealth.go).
	// A checkout whose index needs a reindex is still ready: the agent just
	// works with that index.
	Index string // "" not read, IndexNone, else IndexHealth.String()
	// IndexReasons are Index's reindex reasons as a list: Dewey's own
	// contain commas, so Index's text can't be split back into them.
	IndexReasons []string
	IndexBuilt   time.Time // graph.db's mtime; zero = no index
	// Pages, blocks and embeddings come from dewey status, which the poll
	// runs only now and then (workspaces_index.go): they are as of
	// IndexStatusAt (zero = never read).
	IndexPages      int
	IndexBlocks     int
	IndexEmbeddings int
	// The Dewey version and index format that built the index, as its
	// status recorded them ("" and 0 for an index built before Dewey
	// 3.9.0 recorded them).
	IndexDeweyVersion string
	IndexFormat       int
	IndexStatusAt     time.Time

	facts *deweyFacts // this read's DW lines, for applyIndexHealth
	// Reindexing: gh-hud is reindexing the checkout's Dewey index
	// (deweyreindex.go), so it takes no dispatch.
	Reindexing bool
	// LastReindex is the checkout's last automatic Dewey reindex (nil:
	// none recorded).
	LastReindex *ReindexResult
	// Upkeeping: gh-hud is keeping the checkout up (upkeep.go), so it
	// takes no dispatch. LastUpkeep is its last upkeep (nil: none yet).
	Upkeeping  bool
	LastUpkeep *UpkeepResult
	// Action is the checkout action asked for by hand that is running
	// here (checkout_actions.go; "" for a sweep's upkeep or reindex, or
	// none); ActionStarted is when the upkeep, reindex or action started
	// (zero when neither runs).
	Action        CheckoutAction
	ActionStarted time.Time
	// Unmanaged: the row isn't a checkout but a machine-wide upkeep pass,
	// carrying its last run as LastUpkeep: a worker's removal of what
	// isn't the fleet's from its ghws root (Dir; upkeep_unmanaged.go), or,
	// with Workspace "overlays" (IsOverlays), a machine's sync of every
	// overlay under its ghws root (upkeep_overlays.go).
	Unmanaged bool
	// UpkeepOnly: a fleet org's plain ghws dir on a worker (ghws.IsPlain),
	// which ghws clones new instances from. Upkeep keeps it current; no
	// dispatch ever targets it, so it's never Ready.
	UpkeepOnly bool
	// Overlay: a stealth overlay (<ghws root>/<workspace>/.uf/<name>, the
	// repo a checkout's top-level symlinks point into), with Repo
	// ".uf/<name>" and its state read against its own upstream (@{u}'s
	// remote, else origin). Upkeep's overlay sync keeps it current
	// (upkeep_overlays.go) and the checkout actions work on it
	// (overlay_actions.go); no dispatch ever targets it, so it's never
	// Ready. Busy is the run in a checkout that links to it.
	Overlay bool

	inUse []int // overlays read: indexes of the busy checkouts linking here
}

// problemUpkeepOnly is Problem for an upkeep-only checkout with nothing
// else to report.
const problemUpkeepOnly = "upkeep only"

// problemOverlay is Problem for an overlay with nothing else to report.
const problemOverlay = "overlay"

// Problem is why a dispatch would not use or would refuse the checkout
// ("" = ready).
func (h CheckoutHealth) Problem() string {
	switch {
	case h.Unmanaged:
		return "not a checkout"
	case h.Err != "":
		return h.Err
	case h.Busy != "":
		return "running " + h.Busy
	case h.Reindexing:
		return busyReindexing
	case h.Upkeeping:
		return busyUpkeep
	case h.NoUpstream:
		return "no upstream remote"
	case len(h.Dirty) > 0:
		return fmt.Sprintf("%d uncommitted", len(h.Dirty))
	case h.Ahead > 0 && h.Behind > 0:
		return h.Default + " diverged"
	case h.Overlay && h.Default != "" && h.Branch != h.Default:
		return "on " + h.Branch
	case h.Overlay:
		return problemOverlay
	case h.UpkeepOnly:
		return problemUpkeepOnly
	}
	return ""
}

// Running is the maintenance running in the checkout, in a few words
// ("saving the work to a draft PR", "upkeep"), "" when none: the action
// asked for by hand, else the sweep's own upkeep or reindex.
func (h CheckoutHealth) Running() string {
	if !h.Reindexing && !h.Upkeeping {
		return ""
	}
	if s := h.Action.Doing(); s != "" {
		return s
	}
	if h.Reindexing {
		return busyReindexing
	}
	return busyUpkeep
}

// Ready reports whether the next dispatch for the repo could run here.
func (h CheckoutHealth) Ready() bool { return h.Problem() == "" }

// LocalOnlyCommits totals the commits on no remote across branches.
func (h CheckoutHealth) LocalOnlyCommits() int {
	n := 0
	for _, l := range h.LocalOnly {
		_, c, _ := strings.Cut(l, "\t")
		k, _ := strconv.Atoi(c)
		n += k
	}
	return n
}

// Workspaces reads every dispatchable checkout on the hub and the enabled
// workers (instances only when dispatch_instances_only), and each
// worker's plain dirs of the fleet's orgs (UpkeepOnly): one script per
// machine, run concurrently. It does not fetch, so behind counts are as
// of each checkout's last fetch.
func (d *Dispatcher) Workspaces(ctx context.Context) []CheckoutHealth {
	snaps := d.agentsSnapshot(ctx)
	busy := map[string]string{} // machine key + "\x00" + dir → ref
	for _, r := range d.snapshot() {
		if recordLive(r, snaps[r.Machine].agents) {
			busy[r.Machine+"\x00"+r.Dir] = r.Ref
		}
	}

	machines := d.upkeepMachines()
	inUse := d.inUseDirs(snaps)
	results := make([][]CheckoutHealth, len(machines))
	var wg sync.WaitGroup
	for i, m := range machines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ix := d.localIndex()
			if !m.Local {
				ix = d.remoteIndex(ctx, m)
			}
			results[i] = d.machineWorkspaces(ctx, m, ix, d.plainIndex(m), busy, inUse[m.key()])
		}()
	}
	wg.Wait()
	for i, m := range machines {
		d.noteOverlayHealth(m.key(), results[i])
	}

	reindexing, reindexes := d.reindexingDirs(), d.lastReindexes()
	upkeeping, upkeeps := d.upkeepingDirs(), d.lastUpkeeps()
	held := d.heldSlots()
	var out []CheckoutHealth
	for _, rows := range results {
		for _, h := range rows {
			if ref, ok := busy[h.Machine+"\x00"+h.Dir]; ok {
				h.Busy = ref
			}
			if dir, ok := reindexing[h.Machine]; ok && samePath(dir, h.Dir) {
				h.Reindexing = true
			}
			if r, ok := reindexes[deweyBaseKey(h.Machine, h.Dir)]; ok {
				h.LastReindex = &r
			}
			if dir, ok := upkeeping[h.Machine]; ok && samePath(dir, h.Dir) {
				h.Upkeeping = true
			}
			if u, ok := upkeeps[deweyBaseKey(h.Machine, h.Dir)]; ok {
				h.LastUpkeep = &u
			}
			if w, ok := held[h.Machine]; ok && (h.Reindexing || h.Upkeeping) && samePath(w.Dir, h.Dir) {
				h.Action, h.ActionStarted = w.Action, w.Started
			}
			out = append(out, h)
		}
	}
	out = append(out, d.unmanagedRows(upkeeping, upkeeps)...)
	return append(out, d.overlayRows(machines, upkeeping, upkeeps)...)
}

// machineWorkspaces checks one machine's checkouts: ix's, plain's as
// UpkeepOnly, and the overlays under its ghws root. busy maps machine key
// + "\x00" + dir to the ref of the live run there; inUse is the machine's
// checkouts with a run (or a dispatch) in them, whose overlays are busy.
func (d *Dispatcher) machineWorkspaces(ctx context.Context, m Machine, ix, plain *ghws.Index, busy map[string]string, inUse []busyDir) []CheckoutHealth {
	var cos []ghws.Checkout
	for _, co := range ix.Checkouts() {
		if d.o().InstancesOnly && !co.Instance {
			continue
		}
		cos = append(cos, co)
	}
	upkeepOnly := map[string]bool{}
	for _, co := range plain.Checkouts() {
		upkeepOnly[co.Dir] = true
		cos = append(cos, co)
	}
	if ix == nil && !m.Local {
		return []CheckoutHealth{{Machine: m.key(), Workspace: "—", Ahead: -1, Behind: -1, Err: "unreachable (no ghws index)"}}
	}
	if len(cos) == 0 && m.GhwsRoot == "" {
		return nil
	}
	dirs := make([]string, len(cos))
	for i, co := range cos {
		dirs[i] = co.Dir
	}
	var script []string
	if len(dirs) > 0 {
		script = append(script, workspacesScript(dirs))
	}
	if m.GhwsRoot != "" {
		busyDirs := make([]string, len(inUse))
		for i, b := range inUse {
			busyDirs[i] = b.Dir
		}
		script = append(script, overlaysReadScript(m.GhwsRoot, busyDirs))
	}
	out, err := m.shell(ctx, strings.Join(script, "\n"))
	byDir := parseWorkspaces(out)
	rows := make([]CheckoutHealth, 0, len(cos))
	for _, co := range cos {
		h, ok := byDir[co.Dir]
		if !ok {
			h = CheckoutHealth{Ahead: -1, Behind: -1, Err: "not read"}
			if err != nil {
				h.Err = err.Error()
			}
		}
		h.Machine, h.Workspace, h.Repo, h.Dir = m.key(), co.Workspace, co.Repo, co.Dir
		h.Busy = busy[h.Machine+"\x00"+h.Dir]
		h.UpkeepOnly = upkeepOnly[co.Dir]
		rows = append(rows, h)
	}
	d.applyIndexHealth(ctx, m, rows, time.Now())
	return append(rows, overlayHealthRows(m, byDir, inUse)...)
}

// overlayHealthRows are the overlay rows of a Workspaces read (byDir's
// Overlay entries, keyed by their path under m's ghws root), in path
// order, each Busy with the first run it's in use by.
func overlayHealthRows(m Machine, byDir map[string]CheckoutHealth, inUse []busyDir) []CheckoutHealth {
	var rels []string
	for rel, h := range byDir {
		if h.Overlay {
			rels = append(rels, rel)
		}
	}
	slices.Sort(rels)
	rows := make([]CheckoutHealth, 0, len(rels))
	for _, rel := range rels {
		h := byDir[rel]
		ws, name, _ := strings.Cut(rel, "/.uf/")
		h.Machine, h.Workspace, h.Repo, h.Dir = m.key(), ws, ".uf/"+name, overlayDir(m.GhwsRoot, rel)
		for _, i := range h.inUse {
			if i >= 0 && i < len(inUse) {
				h.Busy = inUse[i].Ref
				break
			}
		}
		h.inUse = nil
		rows = append(rows, h)
	}
	return rows
}

// busyDir is a checkout with a live run (Ref) or a dispatch claiming it.
type busyDir struct{ Dir, Ref string }

// inUseDirs are each machine's busy checkouts (machine key → dirs): those
// with a live run, a herdr agent, or a dispatch claiming them. Their
// overlays are in use.
func (d *Dispatcher) inUseDirs(snaps map[string]agentSnapshot) map[string][]busyDir {
	out := map[string][]busyDir{}
	seen := map[string]bool{}
	add := func(machine, dir, ref string) {
		if dir == "" || seen[machine+"\x00"+dir] {
			return
		}
		seen[machine+"\x00"+dir] = true
		out[machine] = append(out[machine], busyDir{Dir: dir, Ref: ref})
	}
	for _, r := range d.snapshot() {
		if recordLive(r, snaps[r.Machine].agents) {
			add(r.Machine, r.Dir, r.Ref)
		}
	}
	for key, s := range snaps {
		for _, a := range s.agents {
			add(key, a.Cwd, "an agent")
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, by := range d.claims {
		rest, ok := strings.CutPrefix(k, "dir|")
		if !ok || by == busyUpkeep {
			continue
		}
		if machine, dir, ok := strings.Cut(rest, "|"); ok {
			add(machine, dir, by)
		}
	}
	return out
}

// overlayDir is the Dir of the overlay at rel under root.
func overlayDir(root, rel string) string {
	return strings.TrimRight(root, "/") + "/" + rel
}

// overlayRel is dir's path under m's ghws root when dir is an overlay
// there (<workspace>/.uf/<name>), else "".
func overlayRel(m Machine, dir string) string {
	if m.GhwsRoot == "" {
		return ""
	}
	rel, ok := strings.CutPrefix(dir, strings.TrimRight(m.GhwsRoot, "/")+"/")
	if !ok {
		return ""
	}
	f := strings.Split(rel, "/")
	if len(f) != 3 || f[0] == "" || f[1] != ".uf" || f[2] == "" || f[2] == "." || f[2] == ".." || f[0] == ".." {
		return ""
	}
	return rel
}

// workspacesScript prints, per checkout dir, a CO line followed by its
// state: BR branch, DEF upstream default (or NOUP), AB ahead/behind of the
// local default branch, ST porcelain lines, LO branches with commits on no
// remote, SH stash count, and the Dewey index check's DW lines without
// dewey status (deweyHealthFragment(false): stat-level facts only). Each
// dir runs in a subshell so a missing one prints ERR and the rest continue.
func workspacesScript(dirs []string) string {
	quoted := make([]string, len(dirs))
	for i, d := range dirs {
		quoted[i] = shellQuoteTilde(d)
	}
	return `for d in ` + strings.Join(quoted, " ") + `; do
printf 'CO %s\n' "$d"
( cd -- "$d" 2>/dev/null || { echo 'ERR checkout missing'; exit 0; }
  printf 'BR %s\n' "$(git rev-parse --abbrev-ref HEAD 2>/dev/null)"
  if git remote get-url upstream >/dev/null 2>&1; then
    def=$(git symbolic-ref -q --short refs/remotes/upstream/HEAD 2>/dev/null); def=${def#upstream/}
    if [ -z "$def" ]; then
      for c in main master; do
        if git rev-parse -q --verify "upstream/$c" >/dev/null; then def=$c; break; fi
      done
    fi
    printf 'DEF %s\n' "$def"
    if [ -n "$def" ] && git rev-parse -q --verify "refs/heads/$def" >/dev/null; then
      printf 'AB %s\n' "$(git rev-list --left-right --count "$def...upstream/$def" 2>/dev/null)"
    fi
  else
    echo NOUP
  fi
` + workTail + deweyHealthFragment(false) + `)
done`
}

// workTail prints a checkout's (or overlay's) own work: ST porcelain
// lines, LO branches with commits on no remote, SH stash count.
const workTail = `  git status --porcelain --untracked-files=all 2>/dev/null | sed 's/^/ST /'
  git for-each-ref --format='%(refname:short)' refs/heads | while read -r b; do
    n=$(git rev-list --count "$b" --not --remotes 2>/dev/null)
    if [ "${n:-0}" -gt 0 ]; then printf 'LO %s\t%s\n' "$b" "$n"; fi
  done
  printf 'SH %s\n' "$(git stash list 2>/dev/null | wc -l | tr -d ' ')"
`

// overlayRemoteFn defines ov_remote, which sets r to the remote an
// overlay syncs from (its upstream's, else origin) and def to that
// remote's default branch; it fails, r and def empty, when there's none.
const overlayRemoteFn = `ov_remote() {
  r= def=
  u=$(git rev-parse --abbrev-ref '@{u}' 2>/dev/null) && r=${u%%/*}
  [ -n "$r" ] || { git remote get-url origin >/dev/null 2>&1 && r=origin; } || return 1
  def=$(git symbolic-ref -q --short "refs/remotes/$r/HEAD" 2>/dev/null); def=${def#"$r"/}
  if [ -z "$def" ]; then
    for c in main master; do
      if git rev-parse -q --verify "refs/remotes/$r/$c" >/dev/null; then def=$c; break; fi
    done
  fi
  return 0
}
`

// overlaysReadScript prints, for every overlay under root (each
// <workspace>/.uf/<name> that is its own git repo), an OVL line with its
// path under root and its state as workspacesScript prints a checkout's,
// read against the remote it syncs from (overlayRemoteFn), without the
// Dewey lines; then an IN line with the index into busy of each checkout
// that links to it.
func overlaysReadScript(root string, busy []string) string {
	var scan strings.Builder
	for i, b := range busy {
		fmt.Fprintf(&scan, "( cd -- %s 2>/dev/null && {\n%s\n} ) | while IFS= read -r x; do printf '%%s\\t%d\\n' \"$x\"; done\n",
			shellQuoteTilde(b), overlayScan, i)
	}
	return `( cd -- ` + shellQuoteTilde(root) + ` 2>/dev/null || exit 0
` + overlayRemoteFn + `inuse=$(
:
` + scan.String() + `)
for o in */.uf/*/; do
  o=${o%/}
  [ -d "$o" ] || continue
  t=$(git -C "$o" rev-parse --show-toplevel 2>/dev/null) || continue
  [ "$t" = "$(cd -- "$o" && pwd -P)" ] || continue
  printf 'OVL %s\n' "$o"
  ( cd -- "$o" || exit 0
    printf 'BR %s\n' "$(git rev-parse --abbrev-ref HEAD 2>/dev/null)"
    if ov_remote; then
      printf 'DEF %s\n' "$def"
      if [ -n "$def" ] && git rev-parse -q --verify "refs/heads/$def" >/dev/null; then
        printf 'AB %s\n' "$(git rev-list --left-right --count "$def...$r/$def" 2>/dev/null)"
      fi
    else
      echo NOUP
    fi
` + workTail + `  )
  [ -z "$inuse" ] || printf '%s\n' "$inuse" | awk -F '\t' -v t="$t" '$1 == t { print "IN " $2 }'
done )`
}

// parseWorkspaces parses workspacesScript output, keyed by dir as given.
// Each checkout's DW lines are parsed apart from the others', so one
// checkout's index facts never mix with the next one's.
func parseWorkspaces(out string) map[string]CheckoutHealth {
	rows := map[string]CheckoutHealth{}
	dir := ""
	var h CheckoutHealth
	var status, dw []string
	flush := func() {
		if dir == "" {
			return
		}
		porcelain := strings.Join(status, "\n")
		h.Dirty = dirtyLinesForRoot(dir, porcelain)
		h.Learnings = len(nonEmptyLines(porcelain)) - len(h.Dirty)
		if f, ok := parseDeweyFacts(strings.Join(dw, "\n")); ok {
			h.facts = &f
		}
		rows[dir] = h
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		tag, rest, _ := strings.Cut(line, " ")
		switch tag {
		case "CO", "OVL":
			flush()
			dir, h, status, dw = rest, CheckoutHealth{Ahead: -1, Behind: -1, Overlay: tag == "OVL"}, nil, nil
		case "IN":
			if i, err := strconv.Atoi(strings.TrimSpace(rest)); err == nil {
				h.inUse = append(h.inUse, i)
			}
		case "ERR":
			h.Err = rest
		case "BR":
			h.Branch = rest
		case "DEF":
			h.Default = rest
		case "NOUP":
			h.NoUpstream = true
		case "AB":
			if f := strings.Fields(rest); len(f) == 2 {
				h.Ahead, _ = strconv.Atoi(f[0])
				h.Behind, _ = strconv.Atoi(f[1])
			}
		case "ST":
			status = append(status, rest)
		case "LO":
			h.LocalOnly = append(h.LocalOnly, rest)
		case "SH":
			h.Stashes, _ = strconv.Atoi(strings.TrimSpace(rest))
		case "DW":
			dw = append(dw, line)
		}
	}
	flush()
	return rows
}
