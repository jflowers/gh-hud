package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
)

// inventoryAt is an Ansible inventory with lap1 at lap1Addr and lap2 at
// .70, both static, the way the dotfiles inventory lays them out.
func inventoryAt(lap1Addr string) string {
	return `workers:
  hosts:
    lap1:
      ansible_host: lap1-fleet
      fleet_static_ipv4:
        interface: ens9
        mac: "38:C9:86:25:93:F8"
        address: ` + lap1Addr + `
    lap2:
      ansible_host: lap2-fleet
      fleet_static_ipv4:
        interface: eno1
        mac: "50:eb:f6:c4:5a:11"
        address: 192.168.1.70/24
`
}

// moveLap1 makes oldSHA...targetSHA a range that moves lap1 from .223 to
// .31 in the inventory.
func moveLap1(g *fakeGH) {
	g.compare = map[string]Comparison{oldSHA + "..." + targetSHA: {Status: "ahead",
		Files: []string{inventoryPath}}}
	g.files = map[string]string{
		oldSHA + ":" + inventoryPath:    inventoryAt("192.168.1.223/24"),
		targetSHA + ":" + inventoryPath: inventoryAt("192.168.1.31/24"),
	}
}

func heldNotes(h *harness) []string {
	var out []string
	for _, n := range h.notes.others() {
		if strings.HasPrefix(n, "fleet: ") && strings.Contains(n, " needs you | ") {
			out = append(out, n)
		}
	}
	return out
}

// A range that moves a machine's static IP holds that machine, before its
// drain: nothing runs on it, the person is told once, and the rest of the
// fleet rolls out. Retry lets the change through.
func TestStaticIP_HoldsTheMovedMachine(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	moveLap1(h.gh)
	h.coord.poll(context.Background())

	snap := h.coord.Snapshot()
	lap1 := stateOf(t, snap, "lap1")
	if lap1.State != StateHeld || lap1.LastErr != "static IP 192.168.1.223/24 → 192.168.1.31/24" {
		t.Fatalf("lap1 = %s %q, want held for the move", lap1.State, lap1.LastErr)
	}
	if !slices.Equal(snap.Held, []string{"lap1"}) {
		t.Errorf("snapshot held = %v, want [lap1]", snap.Held)
	}
	for _, name := range []string{"lap2", "hub"} {
		if st := stateOf(t, snap, name).State; st != StateCurrent {
			t.Errorf("%s = %s, want current: the rest of the fleet goes on", name, st)
		}
	}
	for _, c := range append(h.run.applyCalls, h.run.ansibleCalls...) {
		if strings.Contains(c, "lap1") {
			t.Errorf("ran %q for held lap1", c)
		}
	}
	notes := heldNotes(h)
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "fleet: lap1 needs you | lap1: static IP 192.168.1.223/24 → 192.168.1.31/24.") ||
		!strings.Contains(notes[0], "press r twice in the fleet view (or run `gh-hud rollout retry-held`).") {
		t.Errorf("held notices = %q, want one for lap1 saying how to go on", notes)
	}
	if d := h.notes.done(); len(d) != 1 || !strings.Contains(d[0], "(1 held)") || !strings.Contains(d[0], "Held for you, a static IP change: lap1") {
		t.Errorf("completion notices = %q, want a partial naming lap1 as held", d)
	}

	// Polls while it waits say nothing more and run nothing on it.
	h.coord.poll(context.Background())
	if st := stateOf(t, h.coord.Snapshot(), "lap1").State; st != StateHeld || len(heldNotes(h)) != 1 {
		t.Errorf("after a poll lap1 = %s with %d held notices, want held with 1", st, len(heldNotes(h)))
	}

	// The person moved it: RetryHeld lets it through like any other machine.
	h.coord.SetPaused(true)
	h.coord.RetryHeld()
	if st := stateOf(t, h.coord.Snapshot(), "lap1"); st.State != StatePending || st.LastErr != "" || h.coord.Paused() {
		t.Errorf("right after RetryHeld lap1 = %s %q, paused %v; want pending, no error, unpaused", st.State, st.LastErr, h.coord.Paused())
	}
	if snap := h.coord.Snapshot(); len(snap.Held) != 0 {
		t.Errorf("snapshot held = %v right after RetryHeld, want none", snap.Held)
	}
	data, err := os.ReadFile(filepath.Join(h.coord.opts.StateDir, "fleet.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved persistedState
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if pm := saved.Machines["lap1"]; pm.State != "" || pm.Held != "" || pm.HoldOK != "static IP 192.168.1.223/24 → 192.168.1.31/24" {
		t.Errorf("saved lap1 = %+v, want not held, with the change let through", pm)
	}
	h.coord.poll(context.Background())
	if st := stateOf(t, h.coord.Snapshot(), "lap1").State; st != StateCurrent {
		t.Fatalf("lap1 after RetryHeld = %s, want current", st)
	}
	if !slices.Contains(h.run.applyCalls, "lap1 "+targetSHA) {
		t.Errorf("applies = %v, want lap1's after RetryHeld", h.run.applyCalls)
	}
	if len(heldNotes(h)) != 1 {
		t.Errorf("held notices = %q, want no second one", heldNotes(h))
	}
	if d := h.notes.done(); len(d) != 2 || !strings.HasPrefix(d[1], "fleet rollout done: "+shortSHA(targetSHA)+" | 3/3") {
		t.Errorf("completion notices = %q, want the full one last", d)
	}
}

// A newer commit on top of an unmoved machine holds it again, without a
// second notice; a commit that leaves its static IP alone doesn't.
func TestStaticIP_NewCommitKeepsTheHoldQuietly(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	moveLap1(h.gh)
	h.coord.poll(context.Background())

	h.gh.sha = nextSHA
	h.gh.compare[oldSHA+"..."+nextSHA] = Comparison{Status: "ahead", Files: []string{inventoryPath, "README.md"}}
	h.gh.compare[targetSHA+"..."+nextSHA] = Comparison{Status: "ahead", Files: []string{"README.md"}}
	h.gh.files[nextSHA+":"+inventoryPath] = inventoryAt("192.168.1.31/24")
	h.coord.poll(context.Background())

	if st := stateOf(t, h.coord.Snapshot(), "lap1").State; st != StateHeld {
		t.Errorf("lap1 = %s, want still held on the new commit", st)
	}
	if n := len(heldNotes(h)); n != 1 {
		t.Errorf("held notices = %d, want 1", n)
	}
	if st := stateOf(t, h.coord.Snapshot(), "lap2").State; st != StateCurrent {
		t.Errorf("lap2 = %s, want current", st)
	}
}

// A hold outlives a restart, without a second notice; so does the change
// RetryHeld let through when the hub restarts before it applies.
func TestStaticIP_Persists(t *testing.T) {
	dir := t.TempDir()
	applied := map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA}
	h := newHarness(t, dir, applied)
	moveLap1(h.gh)
	h.coord.poll(context.Background())

	h2 := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA})
	moveLap1(h2.gh)
	if st := stateOf(t, h2.coord.Snapshot(), "lap1"); st.State != StateHeld || !strings.Contains(st.LastErr, "→ 192.168.1.31/24") {
		t.Fatalf("lap1 after restart = %s %q, want held", st.State, st.LastErr)
	}
	h2.coord.poll(context.Background())
	if st := stateOf(t, h2.coord.Snapshot(), "lap1").State; st != StateHeld || len(heldNotes(h2)) != 0 {
		t.Errorf("lap1 = %s with notices %q, want held with none new", st, heldNotes(h2))
	}

	h2.coord.RetryHeld() // lets it through; the hub restarts before it applies
	h2.coord.SetPaused(true)
	h3 := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA})
	moveLap1(h3.gh)
	h3.coord.SetPaused(false)
	h3.coord.poll(context.Background())
	if st := stateOf(t, h3.coord.Snapshot(), "lap1").State; st != StateCurrent {
		t.Errorf("lap1 = %s, want current: the restart kept RetryHeld's go-ahead", st)
	}
}

// Ranges that can't move a static IP hold nothing.
func TestStaticIP_NoHold(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(h *harness)
	}{
		{"another host's comment", func(h *harness) {
			moveLap1(h.gh)
			h.gh.files[targetSHA+":"+inventoryPath] = strings.Replace(inventoryAt("192.168.1.223/24"),
				"lap2-fleet", "lap2-fleet # renamed", 1)
		}},
		{"same address, mac case", func(h *harness) {
			moveLap1(h.gh)
			h.gh.files[targetSHA+":"+inventoryPath] = strings.Replace(inventoryAt("192.168.1.223/24"),
				"38:C9:86:25:93:F8", "38:c9:86:25:93:f8", 1)
		}},
		{"ansible change elsewhere", func(h *harness) {
			ansibleRange(h.gh) // no inventory file: FileAt would fail
		}},
		{"no inventory at either commit", func(h *harness) {
			moveLap1(h.gh)
			h.gh.files = nil
		}},
		{"ansible off", func(h *harness) {
			moveLap1(h.gh)
			h.coord.opts.Config.Ansible = config.FleetAnsibleOff
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
			tc.edit(h)
			h.coord.poll(context.Background())
			if st := stateOf(t, h.coord.Snapshot(), "lap1").State; st != StateCurrent {
				t.Errorf("lap1 = %s, want current", st)
			}
			if n := heldNotes(h); len(n) != 0 {
				t.Errorf("held notices = %q, want none", n)
			}
		})
	}
}

// An inventory it can't read, in a range that may change it, holds the
// machine: a guess either way could cut it off.
func TestStaticIP_UnreadableHolds(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA})
	moveLap1(h.gh)
	h.gh.fileErr = errors.New("gh: Bad Gateway (HTTP 502)")
	h.coord.poll(context.Background())
	st := stateOf(t, h.coord.Snapshot(), "lap1")
	if st.State != StateHeld || !strings.HasPrefix(st.LastErr, "can't read ansible/inventory.yml at "+shortSHA(oldSHA)) {
		t.Errorf("lap1 = %s %q, want held, saying it can't read the inventory", st.State, st.LastErr)
	}
}

// Every guard in holdReason does its own job: a machine with nothing
// applied yet holds nothing, while a comparison that can't clear the
// change — unreadable, truncated, or not ahead — still holds for the move.
func TestStaticIP_HoldReasonGuards(t *testing.T) {
	for _, tc := range []struct {
		name    string
		applied map[string]string
		edit    func(h *harness)
		want    string // "" = current; otherwise a prefix of the hold reason
	}{
		{"never applied", map[string]string{"lap1": "", "lap2": targetSHA, "hub": targetSHA}, func(h *harness) {
			moveLap1(h.gh)
		}, ""},
		{"compare unreadable", map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA}, func(h *harness) {
			moveLap1(h.gh)
			delete(h.gh.compare, oldSHA+"..."+targetSHA)
		}, "static IP 192.168.1.223/24 → 192.168.1.31/24"},
		{"compare truncated", map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA}, func(h *harness) {
			moveLap1(h.gh)
			h.gh.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Truncated: true, Files: []string{inventoryPath}}
		}, "static IP 192.168.1.223/24 → 192.168.1.31/24"},
		{"target not ahead", map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA}, func(h *harness) {
			moveLap1(h.gh)
			h.gh.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "diverged", Files: []string{inventoryPath}}
		}, "static IP 192.168.1.223/24 → 192.168.1.31/24"},
		{"target-side read fails", map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA}, func(h *harness) {
			moveLap1(h.gh)
			h.gh.fileErrs = map[string]error{targetSHA: errors.New("gh: Bad Gateway (HTTP 502)")}
		}, "can't read ansible/inventory.yml at " + shortSHA(targetSHA)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, t.TempDir(), tc.applied)
			tc.edit(h)
			h.coord.poll(context.Background())
			st := stateOf(t, h.coord.Snapshot(), "lap1")
			if tc.want == "" {
				if st.State != StateCurrent {
					t.Errorf("lap1 = %s %q, want current", st.State, st.LastErr)
				}
				if n := heldNotes(h); len(n) != 0 {
					t.Errorf("held notices = %q, want none", n)
				}
				return
			}
			if st.State != StateHeld || !strings.HasPrefix(st.LastErr, tc.want) {
				t.Errorf("lap1 = %s %q, want held for %q", st.State, st.LastErr, tc.want)
			}
		})
	}
}

// With [fleet] alertmanager set, the hold goes to Slack too, as kind held.
func TestStaticIP_Alertmanager(t *testing.T) {
	h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA},
		func(_ *harness, opts *Options) { opts.Config.Alertmanager = "lap2" })
	moveLap1(h.gh)
	h.coord.poll(context.Background())
	h.coord.announceWork.Wait()

	var kinds []string
	for _, p := range h.run.announced() {
		_, payload, _ := strings.Cut(p, " ")
		var alerts []struct {
			Labels      map[string]string `json:"labels"`
			Annotations map[string]string `json:"annotations"`
		}
		if err := json.Unmarshal([]byte(payload), &alerts); err != nil || len(alerts) != 1 {
			t.Fatalf("payload %q: %v", payload, err)
		}
		kinds = append(kinds, alerts[0].Labels["kind"])
		if l := alerts[0].Labels; l["kind"] == "held" && (alerts[0].Annotations["title"] != "fleet: lap1 needs you" || l["machine"] != "lap1") {
			t.Errorf("held alert = %v %v, want lap1's title and machine label", l, alerts[0].Annotations)
		}
	}
	if !slices.Contains(kinds, "held") {
		t.Errorf("posted kinds = %v, want one held", kinds)
	}
}

func TestParseStatics(t *testing.T) {
	inv := `all:
  children:
    workers:
      hosts:
        a:
          fleet_static_ipv4: {interface: e0, mac: "AA:BB", address: 10.0.0.2/24}
        b:
          ansible_host: b
    hubs:
      hosts:
        c:
`
	got, err := parseStatics([]byte(inv))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]staticIPv4{"a": {Interface: "e0", MAC: "aa:bb", Address: "10.0.0.2/24"}}
	if len(got) != 1 || got["a"] != want["a"] {
		t.Errorf("parseStatics = %v, want %v", got, want)
	}
	if _, err := parseStatics([]byte("workers: [")); err == nil {
		t.Error("parseStatics of bad YAML: no error")
	}
}

func TestStaticChange(t *testing.T) {
	a := staticIPv4{Interface: "e0", MAC: "aa", Address: "10.0.0.2/24"}
	for _, tc := range []struct {
		old, new map[string]staticIPv4
		want     string
	}{
		{nil, nil, ""},
		{map[string]staticIPv4{"h": a}, map[string]staticIPv4{"h": a}, ""},
		{nil, map[string]staticIPv4{"h": a}, "static IP set to 10.0.0.2/24"},
		{map[string]staticIPv4{"h": a}, map[string]staticIPv4{"h": {Interface: "e0", MAC: "aa", Address: "10.0.0.3/24"}}, "static IP 10.0.0.2/24 → 10.0.0.3/24"},
		{map[string]staticIPv4{"h": a}, nil, "static IP removed (was 10.0.0.2/24)"},
		{map[string]staticIPv4{"h": a}, map[string]staticIPv4{"h": {Interface: "e1", MAC: "aa", Address: a.Address}}, "static IP interface e0 → e1"},
		{map[string]staticIPv4{"h": a}, map[string]staticIPv4{"h": {Interface: "e0", MAC: "bb", Address: a.Address}}, "static IP MAC aa → bb"},
	} {
		if got := staticChange(tc.old, tc.new, "h"); got != tc.want {
			t.Errorf("staticChange(%v, %v) = %q, want %q", tc.old, tc.new, got, tc.want)
		}
	}
}

// A round with one machine skipped and another held says both, in the
// title and the body.
func TestStaticIP_DoneNoticeSkippedAndHeld(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	moveLap1(h.gh)
	h.run.statusErr["lap2"] = errors.New("ssh lap2: no route to host")
	h.coord.poll(context.Background())

	d := h.notes.done()
	want := "fleet rollout done: " + shortSHA(targetSHA) + " (1 skipped, 1 held) | 1/3 machines current; applied on hub." +
		" Skipped, unreachable: lap2; they get it once they're back." +
		" Held for you, a static IP change: lap1; move it by hand, then press r twice."
	if len(d) != 1 || d[0] != want {
		t.Errorf("completion notices = %q\nwant [%q]", d, want)
	}
}

// An applied commit that isn't a full SHA never goes to GitHub as a ref:
// the machine is held, saying why.
func TestStaticIP_AppliedNotASHAHolds(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": "--output=x", "lap2": targetSHA, "hub": targetSHA})
	h.gh.compare = map[string]Comparison{}
	h.coord.poll(context.Background())
	st := stateOf(t, h.coord.Snapshot(), "lap1")
	if st.State != StateHeld || st.LastErr != "can't check its static IP: --output=x is not a full commit SHA" {
		t.Errorf("lap1 = %s %q, want held for the bad ref", st.State, st.LastErr)
	}
}
