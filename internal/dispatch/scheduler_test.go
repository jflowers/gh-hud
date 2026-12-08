package dispatch

import (
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

func localM(slots int) Machine {
	return Machine{Name: "hub", Max: slots, Enabled: true, Local: true}
}

func remoteM(name string, slots int) Machine {
	return Machine{Name: name, SSH: name, Max: slots, GhwsRoot: "~/Projects/github", Enabled: true}
}

func testView() machineView {
	return machineView{
		local: localM(2),
		remotes: []Machine{
			remoteM("lap1", 2),
			remoteM("lap2", 4),
		},
		reach:           map[string]bool{"lap1": true, "lap2": true},
		live:            map[string]int{},
		liveRefMachines: map[string]map[string]bool{},
		liveDirs:        map[string]map[string]bool{},
		index:           map[string]*ghws.Index{},
	}
}

func machineNames(ms []Machine) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, machineLabel(m))
	}
	return out
}

func equalNames(got []string, want ...string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestPickMachinesRanking(t *testing.T) {
	// All free: local wins the tie by coming first.
	v := testView()
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap1", "lap2") {
		t.Errorf("all free = %v, want hub lap1 lap2", got)
	}

	// Fewest running first: lap2 runs none, the others one each.
	// (The local machine's live count is keyed by "" like Record.Machine.)
	v.live[""], v.live["lap1"] = 1, 1
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "lap2", "hub", "lap1") {
		t.Errorf("fewest running = %v, want lap2 hub lap1", got)
	}

	// Equal counts keep config order after local, whatever the slot
	// counts (lap2 has 4 slots and would win on free fraction).
	v.live[""], v.live["lap1"], v.live["lap2"] = 1, 1, 1
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap1", "lap2") {
		t.Errorf("tie = %v, want hub lap1 lap2", got)
	}

	// A machine that finishes one is next in line, even with fewer free
	// slots than another (lap1 1/2 free vs lap2 2/4).
	v.live[""], v.live["lap1"], v.live["lap2"] = 2, 1, 2
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "lap1", "lap2") {
		t.Errorf("one finished = %v, want lap1 lap2 (hub full)", got)
	}
}

// The fleet's fill order: hub, then the remotes in config order, round
// by round, each machine dropping out once full.
func TestPickMachinesDispatchFirst(t *testing.T) {
	// dispatch_first puts lap2 ahead of the hub on a tie.
	v := testView()
	v.first = []string{"lap2"}
	it := model.Item{Repo: "acme/r", Num: 1}
	if got := machineNames(pickMachines(v, TaskReview, it)); !equalNames(got, "lap2", "hub", "lap1") {
		t.Errorf("all free = %v, want lap2 hub lap1", got)
	}
	// Fewest running still decides first: lap2 busy, the others idle.
	v.live = map[string]int{"lap2": 1}
	if got := machineNames(pickMachines(v, TaskReview, it)); !equalNames(got, "hub", "lap1", "lap2") {
		t.Errorf("lap2 busy = %v, want hub lap1 lap2", got)
	}
	// Several, in the order given.
	v.live = map[string]int{}
	v.first = []string{"lap1", "lap2"}
	if got := machineNames(pickMachines(v, TaskReview, it)); !equalNames(got, "lap1", "lap2", "hub") {
		t.Errorf("lap1, lap2 first = %v, want lap1 lap2 hub", got)
	}
}

func TestPickMachinesFillOrder(t *testing.T) {
	v := testView()
	v.local = localM(3)
	v.remotes = []Machine{remoteM("lap2", 4), remoteM("lap1", 2)}
	var got []string
	for range 9 {
		ms := pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})
		if len(ms) == 0 {
			break
		}
		got = append(got, machineLabel(ms[0]))
		v.live[ms[0].key()]++
	}
	want := []string{"hub", "lap2", "lap1", "hub", "lap2", "lap1", "hub", "lap2", "lap2"}
	if !equalNames(got, want...) {
		t.Errorf("fill order = %v, want %v", got, want)
	}
}

func TestPickMachinesFull(t *testing.T) {
	v := testView()
	v.live["lap1"] = 2 // full
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap2") {
		t.Errorf("full lap1 = %v, want hub lap2", got)
	}
	v.live[""] = 2
	v.live["lap2"] = 4
	if got := pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1}); len(got) != 0 {
		t.Errorf("all full = %v, want none", got)
	}
}

func TestPickMachinesUnreachableAndDisabled(t *testing.T) {
	v := testView()
	v.reach["lap1"] = false
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap2") {
		t.Errorf("unreachable lap1 = %v, want hub lap2", got)
	}
	// A machine missing from herdr's status list is unreachable too.
	v.reach = map[string]bool{"lap1": true}
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap1") {
		t.Errorf("unknown lap2 = %v, want hub lap1", got)
	}
	remotes := []Machine{remoteM("lap1", 2), remoteM("lap2", 4)}
	remotes[1].Enabled = false
	v.remotes = remotes
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap1") {
		t.Errorf("disabled lap2 = %v, want hub lap1", got)
	}
}

func TestPickMachinesTaskAllowlist(t *testing.T) {
	v := testView()
	remotes := []Machine{remoteM("lap1", 2), remoteM("lap2", 4)}
	remotes[0].Tasks = []string{"review"}
	v.remotes = remotes
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap1", "lap2") {
		t.Errorf("review = %v, want all three", got)
	}
	if got := machineNames(pickMachines(v, TaskRebase, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap2") {
		t.Errorf("rebase = %v, want hub lap2 (lap1 allowlist)", got)
	}
}

func TestPickMachinesRefDedupe(t *testing.T) {
	v := testView()
	// acme/r#7 live on lap1: only lap1 (and nothing else) may take it.
	v.liveRefMachines["acme/r#7"] = map[string]bool{"lap1": true}
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 7})); !equalNames(got, "lap1") {
		t.Errorf("ref live on lap1 = %v, want lap1 only", got)
	}
	// A different ref is unaffected.
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 8})); !equalNames(got, "hub", "lap1", "lap2") {
		t.Errorf("other ref = %v, want all three", got)
	}
	// Live locally: remotes are blocked, local stays eligible.
	v.liveRefMachines["acme/r#7"] = map[string]bool{"": true}
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 7})); !equalNames(got, "hub") {
		t.Errorf("ref live locally = %v, want hub only", got)
	}
}

func TestPickMachinesDraining(t *testing.T) {
	v := testView()
	// The fleet rollout drains lap1 and the hub: neither gets placements.
	v.draining = map[string]bool{"lap1": true, "": true}
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "lap2") {
		t.Errorf("draining lap1+hub = %v, want lap2 only", got)
	}
	// Draining only a remote keeps local eligible.
	v.draining = map[string]bool{"lap1": true}
	if got := machineNames(pickMachines(v, TaskReview, model.Item{Repo: "acme/r", Num: 1})); !equalNames(got, "hub", "lap2") {
		t.Errorf("draining lap1 = %v, want hub lap2", got)
	}
}

// testIndex builds an index with a base and an instance checkout for one
// repo, plus an instance of another repo.
func testIndex(root string) *ghws.Index {
	return ghws.NewIndex([]ghws.Checkout{
		{Workspace: "acme", Repo: "acme/r", Dir: root + "/acme/r", Branch: "", Instance: false},
		{Workspace: "acme@dev", Repo: "acme/r", Dir: root + "/acme@dev/r", Branch: "feat/x", Instance: true},
		{Workspace: "acme@bot", Repo: "acme/other", Dir: root + "/acme@bot/other", Branch: "", Instance: true},
	})
}

func TestCandidatesInstancesOnly(t *testing.T) {
	v := testView()
	v.index[""] = testIndex("/hub")
	v.index["lap1"] = testIndex("/home/me/gh")

	// instances-only: base workspaces are never targets, locally or
	// remotely; branch-matching instances come first.
	cands := candidates(v, TaskReview, model.Item{Repo: "acme/r", Num: 1, HeadBranch: "feat/x"}, true)
	if len(cands) != 2 {
		t.Fatalf("candidates = %d, want 2 (instances only): %+v", len(cands), cands)
	}
	for _, c := range cands {
		if !c.checkout.Instance {
			t.Errorf("non-instance target: %+v", c.checkout)
		}
	}
	if cands[0].checkout.Dir != "/hub/acme@dev/r" || !cands[0].machine.Local {
		t.Errorf("first candidate = %+v, want hub branch-matching instance", cands[0])
	}
	if cands[1].machine.Name != "lap1" || cands[1].checkout.Dir != "/home/me/gh/acme@dev/r" {
		t.Errorf("second candidate = %+v, want lap1 instance", cands[1])
	}

	// Instances-only off: the base clone is also a candidate.
	cands = candidates(v, TaskReview, model.Item{Repo: "acme/r", Num: 1, HeadBranch: "feat/x"}, false)
	if len(cands) != 4 {
		t.Fatalf("candidates = %d, want 4 (base clones included): %+v", len(cands), cands)
	}

	// No checkout for the repo on any machine: no candidates.
	if cands := candidates(v, TaskReview, model.Item{Repo: "acme/missing", Num: 1, HeadBranch: ""}, true); len(cands) != 0 {
		t.Errorf("unknown repo candidates = %+v, want none", cands)
	}
}

// A machine's second checkout waits until every machine's first has had
// its turn: mini2's two fullsend checkouts once took the whole dispatch's
// time (an opencode that couldn't start there) and left hub, lap2 and
// lap1 untried for hours.
func TestCandidatesRoundRobinAcrossMachines(t *testing.T) {
	v := testView()
	two := func(root string) *ghws.Index {
		return ghws.NewIndex([]ghws.Checkout{
			{Workspace: "acme@a", Repo: "acme/r", Dir: root + "/acme@a/r", Instance: true},
			{Workspace: "acme@b", Repo: "acme/r", Dir: root + "/acme@b/r", Instance: true},
		})
	}
	v.index[""] = two("/hub")
	v.index["lap1"] = two("/l1")
	v.index["lap2"] = ghws.NewIndex([]ghws.Checkout{
		{Workspace: "acme@c", Repo: "acme/r", Dir: "/l2/acme@c/r", Instance: true},
	})
	cands := candidates(v, TaskReview, model.Item{Repo: "acme/r", Num: 1}, true)
	var got []string
	for _, c := range cands {
		got = append(got, placementLabel(c))
	}
	want := []string{"acme@a", "lap1:acme@a", "lap2:acme@c", "acme@b", "lap1:acme@b"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

func TestCandidatesSkipBusyDir(t *testing.T) {
	v := testView()
	v.index[""] = testIndex("/hub")
	v.liveDirs[""] = map[string]bool{"/hub/acme@dev/r": true}
	cands := candidates(v, TaskReview, model.Item{Repo: "acme/r", Num: 1, HeadBranch: "feat/x"}, true)
	if len(cands) != 0 {
		t.Errorf("busy hub instance still offered: %+v", cands)
	}
}

func TestCandidatesMachineWithoutIndex(t *testing.T) {
	v := testView()
	v.index[""] = testIndex("/hub")
	v.index["lap1"] = nil // scan failed / in flight
	cands := candidates(v, TaskReview, model.Item{Repo: "acme/r", Num: 1, HeadBranch: "feat/x"}, true)
	if len(cands) != 1 || !cands[0].machine.Local {
		t.Errorf("candidates = %+v, want hub only", cands)
	}
}

func TestPlacementLabel(t *testing.T) {
	p := placement{machine: localM(2), checkout: ghws.Checkout{Workspace: "acme@dev"}}
	if placementLabel(p) != "acme@dev" {
		t.Errorf("hub label = %q", placementLabel(p))
	}
	p.machine = remoteM("lap1", 2)
	if placementLabel(p) != "lap1:acme@dev" {
		t.Errorf("remote label = %q", placementLabel(p))
	}
}

// An issue in a stealth overlay's repo ([[overlays]]) runs in an instance
// checkout of the repo the overlay is linked into; a PR task keeps the
// PR's own repo, and the refusal names both repos.
func TestCandidatesOverlayIssue(t *testing.T) {
	v := testView()
	v.index[""] = testIndex("/hub")
	v.overlays = map[string]string{"jflowers/acme-uf-r": "acme/r"}

	issue := model.Item{Repo: "jflowers/acme-uf-r", Num: 3, Labels: []string{"dewey-distill"}}
	cands := candidates(v, TaskIssue, issue, true)
	if len(cands) != 1 || cands[0].checkout.Dir != "/hub/acme@dev/r" {
		t.Fatalf("overlay issue candidates = %+v, want the acme/r instance", cands)
	}
	// Case-insensitive on the overlay repo.
	issue.Repo = "JFlowers/Acme-UF-R"
	if cands := candidates(v, TaskIssue, issue, true); len(cands) != 1 {
		t.Errorf("mixed-case overlay repo: candidates = %+v, want 1", cands)
	}

	pr := model.Item{Repo: "jflowers/acme-uf-r", Num: 4, Kind: model.KindPR}
	if cands := candidates(v, TaskFeedback, pr, true); len(cands) != 0 {
		t.Errorf("overlay PR task candidates = %+v, want none (a PR checks out in its own repo)", cands)
	}

	v.index[""] = ghws.NewIndex(nil)
	got := noPlacement(v, TaskIssue, model.Item{Repo: "jflowers/acme-uf-r", Num: 3}, true)
	if !strings.Contains(got, "no @ instance checkout of acme/r (jflowers/acme-uf-r is an overlay linked into it)") {
		t.Errorf("noPlacement = %q", got)
	}
}

func TestPlaceRepo(t *testing.T) {
	ov := map[string]string{"o/uf-x": "o/x"}
	for _, tc := range []struct {
		task       Task
		repo, want string
	}{
		{TaskIssue, "o/uf-x", "o/x"},
		{TaskIssue, "o/y", "o/y"},
		{TaskReview, "o/uf-x", "o/uf-x"},
		{TaskCI, "o/uf-x", "o/uf-x"},
	} {
		if got := placeRepo(ov, tc.task, tc.repo); got != tc.want {
			t.Errorf("placeRepo(%s, %s) = %s, want %s", tc.task, tc.repo, got, tc.want)
		}
	}
	if got := placeRepo(nil, TaskIssue, "o/uf-x"); got != "o/uf-x" {
		t.Errorf("no overlays: %s", got)
	}
}

// A workspace whose overlays have work in them takes no dispatch: its
// checkouts are passed by for the other machines', but for an issue run
// resuming its own leftovers there, and noPlacement says which overlay
// held the item up.
func TestCandidatesSkipOverlayWork(t *testing.T) {
	v := testView()
	v.index[""] = testIndex("/hub")
	v.index["lap1"] = testIndex("/home/me/gh")
	v.overlayWork = map[string]map[string]string{"": {"acme@dev": "overlay .uf/r: 5 uncommitted"}}
	review := model.Item{Repo: "acme/r", Num: 1, HeadBranch: "feat/x"}

	cands := candidates(v, TaskReview, review, true)
	if len(cands) != 1 || cands[0].machine.Name != "lap1" {
		t.Fatalf("candidates = %+v, want lap1's instance only", cands)
	}

	issue := model.Item{Repo: "acme/r", Num: 9}
	v.leftovers = map[string]string{"\x00/hub/acme@dev/r": "acme/r#9"}
	if cands := candidates(v, TaskIssue, issue, true); len(cands) != 2 || !cands[0].machine.Local {
		t.Errorf("resuming issue candidates = %+v, want the hub's checkout too", cands)
	}
	issue.Num = 10
	if cands := candidates(v, TaskIssue, issue, true); len(cands) != 1 {
		t.Errorf("another issue's candidates = %+v, want lap1's only", cands)
	}

	v.index["lap1"] = nil
	got := noPlacement(v, TaskReview, review, true)
	want := "every @ instance checkout of acme/r is busy or behind an overlay with work in it (1 on hub, lap1, lap2): acme@dev (overlay .uf/r: 5 uncommitted)"
	if got != want {
		t.Errorf("noPlacement = %q\nwant         %q", got, want)
	}
}
