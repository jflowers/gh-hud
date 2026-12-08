package dispatch

// Placement around an overlay with work in it. A stealth overlay
// (<workspace>/.uf/<name>) is shared by every checkout of its workspace,
// and a dispatch refuses to start while one holds uncommitted changes or
// commits its upstream doesn't have (overlaySyncScript). Placement used to
// find that out only at launch, after preflight had moved the checkout:
// on 2026-12-07 an issue run left five untracked spec files in mini2's
// fullsend-ai@enceladus/.uf/fullsend, and ten reviews and feedback runs
// over eleven hours picked a checkout there and failed at "overlays".
//
// Now the dispatcher remembers, per machine and workspace, why its
// overlays refuse a dispatch: each Workspaces read sets a machine's
// whole set from its overlay rows (noteOverlayHealth), and a launch an
// overlay refused adds its workspace at once (noteOverlayRefused), so the
// rest of the pass passes it by too. candidates skips the checkouts of
// such a workspace, but for an issue run resuming its own leftovers there
// (which skips the overlay sync). noPlacement says why when that leaves
// nothing.

import (
	"fmt"
	"maps"
	"sort"
	"strings"

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// overlayWorkWhy says why the overlay row h refuses a dispatch ("" when it
// doesn't): uncommitted changes (learnings and Dewey's cache aside) or
// commits on its default branch its upstream doesn't have.
func overlayWorkWhy(h CheckoutHealth) string {
	var why []string
	if n := len(h.Dirty); n > 0 {
		why = append(why, fmt.Sprintf("%d uncommitted", n))
	}
	if h.Ahead > 0 {
		why = append(why, fmt.Sprintf("%d unpushed commit(s)", h.Ahead))
	}
	if len(why) == 0 {
		return ""
	}
	return "overlay " + h.Repo + ": " + strings.Join(why, ", ")
}

// noteOverlayHealth replaces what the dispatcher knows of machine's
// overlays with rows, its part of a Workspaces read. A read that got
// nothing (every row an error: unreachable, the script failed) keeps
// what it knew.
func (d *Dispatcher) noteOverlayHealth(machine string, rows []CheckoutHealth) {
	read := false
	work := map[string]string{}
	for _, h := range rows {
		if h.Err == "" {
			read = true
		}
		if !h.Overlay || h.Err != "" {
			continue
		}
		if why := overlayWorkWhy(h); why != "" {
			if work[h.Workspace] != "" {
				why = work[h.Workspace] + "; " + why
			}
			work[h.Workspace] = why
		}
	}
	if !read {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.overlayWork == nil {
		d.overlayWork = map[string]map[string]string{}
	}
	if len(work) == 0 {
		delete(d.overlayWork, machine)
		return
	}
	d.overlayWork[machine] = work
}

// noteOverlayRefused records that workspace's overlays on machine refused
// a launch, why: placement passes the workspace by until a Workspaces
// read finds its overlays clean.
func (d *Dispatcher) noteOverlayRefused(machine, workspace, why string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.overlayWork == nil {
		d.overlayWork = map[string]map[string]string{}
	}
	if d.overlayWork[machine] == nil {
		d.overlayWork[machine] = map[string]string{}
	}
	d.overlayWork[machine][workspace] = why
}

// clearOverlayWork forgets workspace's overlay work on machine (upkeep
// saved it away).
func (d *Dispatcher) clearOverlayWork(machine, workspace string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.overlayWork[machine], workspace)
}

// overlayWorkSnapshot copies overlayWork for a machine view.
func (d *Dispatcher) overlayWorkSnapshot() map[string]map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make(map[string]map[string]string, len(d.overlayWork))
	for mk, ws := range d.overlayWork {
		out[mk] = maps.Clone(ws)
	}
	return out
}

// leftoverRefs maps machine key + "\x00" + dir to the issue whose run left
// work there that a retry may resume (ownLeftovers: the newest finished
// run there, an issue run that left work upkeep hasn't backed up).
func leftoverRefs(recs []Record) map[string]string {
	out := map[string]string{}
	seen := map[string]bool{}
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		if !finished(r) {
			continue
		}
		k := r.Machine + "\x00" + r.Dir
		if seen[k] {
			continue
		}
		seen[k] = true
		if r.Task == TaskIssue && len(r.Left) > 0 && r.Backup == "" {
			out[k] = r.Ref
		}
	}
	return out
}

// overlayBlocked says why co on m takes no dispatch of task for it because
// of its workspace's overlays ("" when it may): an issue run resuming its
// own leftovers in co skips the overlay sync, so it may.
func overlayBlocked(v machineView, task Task, it model.Item, m Machine, co ghws.Checkout) string {
	why := v.overlayWork[m.key()][co.Workspace]
	if why == "" {
		return ""
	}
	if task == TaskIssue && v.leftovers[m.key()+"\x00"+co.Dir] == it.Ref() {
		return ""
	}
	return why
}

// overlayRefusals lists, for noPlacement, the workspaces whose overlays
// kept the item's checkouts on ms from it: "lap1:acme@fox (overlay
// .uf/acme: 2 uncommitted)", in order.
func overlayRefusals(v machineView, task Task, it model.Item, ms []Machine, instancesOnly bool) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range ms {
		ix := v.index[m.key()]
		if ix == nil {
			continue
		}
		for _, co := range ix.Resolve(placeRepo(v.overlays, task, it.Repo), it.HeadBranch) {
			if instancesOnly && !co.Instance {
				continue
			}
			why := overlayBlocked(v, task, it, m, co)
			if why == "" {
				continue
			}
			where := placementLabel(placement{machine: m, checkout: co})
			if !seen[where] {
				seen[where] = true
				out = append(out, where+" ("+why+")")
			}
		}
	}
	sort.Strings(out)
	return out
}
