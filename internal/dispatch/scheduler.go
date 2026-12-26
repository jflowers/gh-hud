package dispatch

// Placement: which machine runs a task. Candidates are machines that are
// enabled, reachable, allow the task, accept the item's labels, have a free
// slot, are not draining (fleet rollout), and don't conflict with a live
// record for the same ref on another machine — ranked by fewest running
// agents, ties keeping dispatch_first's machines first, then the hub, then
// config order. The order is
// deterministic: with every machine idle the hub takes the first agent,
// then each remote in config order; once each runs one, a second goes the
// same way round, and a machine that finishes one is next in line.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// machineView is the scheduler's snapshot of dispatch state across
// machines: a pure value, so placement decisions are table-testable.
type machineView struct {
	local           Machine                          // hub machine, Max = local slot count
	remotes         []Machine                        // enabled remotes, config order
	reach           map[string]bool                  // remote name → herdr-reachable
	reachUnknown    bool                             // reach was never probed: no remote reads as unreachable
	live            map[string]int                   // record machine key → live count
	liveRefMachines map[string]map[string]bool       // ref → machine keys running it
	liveRef         map[string]Record                // ref → a live record on it
	liveDirs        map[string]map[string]bool       // machine key → dirs with a live record
	draining        map[string]bool                  // machine key → drained for fleet rollout
	index           map[string]*ghws.Index           // machine key → checkout index
	first           []string                         // dispatch_first: names first in line
	overlays        map[string]string                // overlay repo (lowercased) → repo it's linked into
	runsOn          func(agent, machine string) bool // [agents.<name>] machines: where each lean agent runs; nil runs none
	// overlayWork: machine key → workspace → why its overlays refuse a
	// dispatch (overlay_placement.go); leftovers: machine key + "\x00" +
	// dir → the issue whose leftovers a retry may resume there.
	overlayWork map[string]map[string]string
	leftovers   map[string]string
}

// placeRepo is the repo whose checkouts take task for it: its own, or for
// an issue filed in a stealth overlay's repo ([[overlays]]), the repo the
// overlay is linked into. Only issues: a PR task checks the PR's head out
// in the checkout, which needs the PR's own repo.
func placeRepo(overlays map[string]string, task Task, repo string) string {
	if task != TaskIssue {
		return repo
	}
	if host := overlays[strings.ToLower(repo)]; host != "" {
		return host
	}
	return repo
}

// placement is one dispatch target: a machine and one of its checkouts.
type placement struct {
	machine  Machine
	checkout ghws.Checkout
}

// pickMachines returns the machines that may take task for the item, best
// first: enabled and reachable, task allowed, its label rules accepting the
// item, a free slot, not draining, and no other machine already running the
// ref (cross-machine ref dedupe). Ranking is by fewest running agents;
// ties go to dispatch_first's machines in its order, then the hub, then
// config order.
func pickMachines(v machineView, task Task, it model.Item) []Machine {
	qualified := []Machine{v.local}
	qualified = append(qualified, v.remotes...)
	if len(v.first) > 0 {
		rank := func(m Machine) int {
			for i, name := range v.first {
				if name == m.Name {
					return i
				}
			}
			return len(v.first)
		}
		sort.SliceStable(qualified, func(i, j int) bool { return rank(qualified[i]) < rank(qualified[j]) })
	}
	out := make([]Machine, 0, len(qualified))
	for _, m := range qualified {
		if machineBlock(v, task, it, m) == "" {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return v.live[out[i].key()] < v.live[out[j].key()]
	})
	return out
}

// machineBlock says why m can't take task for the item now ("" when it
// can). The lasting reasons (off, the task, the item's labels) come before
// the passing ones (unreachable, draining, full, the item running
// elsewhere), except that an unreachable machine says so first.
func machineBlock(v machineView, task Task, it model.Item, m Machine) string {
	if b := lastingBlock(v, task, m); b != "" {
		return b
	}
	if b := m.labelBlock(it.Labels); b != "" {
		return b
	}
	return passingBlock(v, it, m)
}

// lastingBlock is machineBlock's reasons that outlast this pass (off, no
// slots, the task, the agent), with unreachable among them so it says so
// first.
func lastingBlock(v machineView, task Task, m Machine) string {
	switch {
	case !m.Enabled:
		return "off"
	case m.Max == 0:
		return "no slots (max_concurrent = 0)"
	case !m.Local && !v.reachUnknown && !v.reach[m.Name]:
		return "unreachable"
	case !m.AllowsTask(TaskBase(task)):
		return "doesn't take " + string(TaskBase(task))
	case taskAgent(task) != "" && (v.runsOn == nil || !v.runsOn(taskAgent(task), machineLabel(m))):
		return "doesn't run " + taskAgent(task)
	}
	return ""
}

// passingBlock is machineBlock's reasons that pass on their own: m is
// draining or full, or the item runs on another machine.
func passingBlock(v machineView, it model.Item, m Machine) string {
	switch {
	case v.draining[m.key()]:
		return "draining for a fleet rollout"
	case v.live[m.key()] >= m.Max:
		return fmt.Sprintf("full (%d of %d running)", v.live[m.key()], m.Max)
	}
	if machines := v.liveRefMachines[it.Ref()]; len(machines) > 0 && !machines[m.key()] {
		return "the item runs elsewhere"
	}
	return ""
}

// labelRefusal says why no enabled machine's label rules take an item with
// labels ("" when at least one does), ignoring every other reason a
// machine may be busy: "no machine takes label opencode-v2-migration:
// local takes only big, lap1 excludes opencode-v2-migration". It needs no
// machine state, so the plan can say it before anything is tried.
func labelRefusal(machines []Machine, labels []string) string {
	var parts []string
	for _, m := range machines {
		if !m.Enabled {
			continue
		}
		b := m.labelBlock(labels)
		if b == "" {
			return ""
		}
		parts = append(parts, machineLabel(m)+" "+b)
	}
	if len(parts) == 0 {
		return ""
	}
	what := "an unlabelled item"
	switch len(labels) {
	case 0:
	case 1:
		what = "label " + labels[0]
	default:
		what = "labels " + strings.Join(labels, ", ")
	}
	return "no machine takes " + what + ": " + strings.Join(parts, ", ")
}

// noPlacement says why candidates found nothing for task on it: no
// machine's label rules take it, every machine blocked (and why, per
// machine), or no free checkout of the repo on the machines that could
// take it.
func noPlacement(v machineView, task Task, it model.Item, instancesOnly bool) string {
	ms := pickMachines(v, task, it)
	if len(ms) == 0 {
		if why := labelRefusal(append([]Machine{v.local}, v.remotes...), it.Labels); why != "" {
			return why
		}
		var parts []string
		for _, m := range append([]Machine{v.local}, v.remotes...) {
			if b := machineBlock(v, task, it, m); b != "off" {
				parts = append(parts, machineLabel(m)+" "+b)
			}
		}
		return "no machine can take it now: " + strings.Join(parts, ", ")
	}
	kind := "checkout"
	if instancesOnly {
		kind = "@ instance checkout"
	}
	total := 0
	for _, m := range ms {
		if ix := v.index[m.key()]; ix != nil {
			for _, co := range ix.Resolve(placeRepo(v.overlays, task, it.Repo), it.HeadBranch) {
				if !instancesOnly || co.Instance {
					total++
				}
			}
		}
	}
	names := make([]string, len(ms))
	for i, m := range ms {
		names[i] = machineLabel(m)
	}
	repo := placeRepo(v.overlays, task, it.Repo)
	if repo != it.Repo {
		repo += " (" + it.Repo + " is an overlay linked into it)"
	}
	if total == 0 {
		return fmt.Sprintf("no %s of %s on %s", kind, repo, strings.Join(names, ", "))
	}
	if ov := overlayRefusals(v, task, it, ms, instancesOnly); len(ov) > 0 {
		return fmt.Sprintf("every %s of %s is busy or behind an overlay with work in it (%d on %s): %s",
			kind, repo, total, strings.Join(names, ", "), strings.Join(ov, ", "))
	}
	return fmt.Sprintf("every %s of %s is busy (%d on %s)", kind, repo, total, strings.Join(names, ", "))
}

// candidates returns ranked placements for the item: load-ranked
// machines' matching checkouts of its repo (branch match first, per
// ghws.Resolve), taken in rounds: every machine's best checkout, then
// every machine's second, and so on. A machine whose checkouts all fail
// the same way (an opencode that can't start there) then costs one
// candidate's time before the next machine is tried, not the whole
// dispatch's: with two checkouts on the first machine, its second used to
// run out the dispatch's time and leave every other machine untried.
// instancesOnly restricts targets to @ instance workspaces; checkouts with
// a live record on the machine are skipped, and so are those of a
// workspace whose overlays have work in them (overlayBlocked).
func candidates(v machineView, task Task, it model.Item, instancesOnly bool) []placement {
	var each [][]placement
	for _, m := range pickMachines(v, task, it) {
		ix := v.index[m.key()]
		if ix == nil {
			continue
		}
		var mine []placement
		for _, co := range ix.Resolve(placeRepo(v.overlays, task, it.Repo), it.HeadBranch) {
			if instancesOnly && !co.Instance {
				continue
			}
			if v.liveDirs[m.key()][co.Dir] || overlayBlocked(v, TaskBase(task), it, m, co) != "" {
				continue
			}
			mine = append(mine, placement{machine: m, checkout: co})
		}
		if len(mine) > 0 {
			each = append(each, mine)
		}
	}
	var out []placement
	for round := 0; ; round++ {
		took := false
		for _, mine := range each {
			if round < len(mine) {
				out = append(out, mine[round])
				took = true
			}
		}
		if !took {
			return out
		}
	}
}

// placementLabel renders a placement for messages: "workspace" locally,
// "machine:workspace" remotely.
func placementLabel(p placement) string {
	if p.machine.Local {
		return p.checkout.Workspace
	}
	return p.machine.Name + ":" + p.checkout.Workspace
}
