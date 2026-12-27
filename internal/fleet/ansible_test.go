package fleet

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
)

// The ansible surface this file pins (jflowers/gh-hud#258): every contract
// element maps to the test that holds it, so a change that breaks one is a
// change to pinned behavior.
//
//   - wire machine state "patching" (draining → patching → applying) and
//     its consumers: TestAnsible_RangeRunsItBeforeEachApply, the Busy/
//     SetMachines/pass-refusal rows (fleet_test.go), and the fleet view
//     rows (internal/ui/fleet_test.go).
//   - the machine's ansible note (hub.proto ansible_note → ms.Ansible):
//     TestAnsible_Persists, TestAnsible_FailPausesBeforeTheApply,
//     TestAnsibleStateLegacyFleetJSON.
//   - [fleet] ansible = auto|off: TestAnsible_Off here, fillFleet rows in
//     internal/config.
//   - the 3h bound on one run: ansibleTimeout (ansible.go) and
//     TestAnsibleTimeoutWrapNamesTheBound.
//   - the bootstrap's arms: TestAnsibleBootstrap_* (ansible_bootstrap_test.go)
//     run the real script — fetch failure, silent skip, export failure,
//     --local, exit propagation, TERM cleanup.
//   - FAIL, no verdict, exec error, and no hub all fail the machine and
//     pause the rollout: TestAnsible_FailPausesBeforeTheApply,
//     TestAnsible_NoVerdictFails, TestAnsible_ExecErrorFailsDespiteOkVerdict,
//     TestAnsible_NoHubFailsTheMachine.

// ansibleRange makes oldSHA...targetSHA a range that changes ansible/.
func ansibleRange(g *fakeGH) {
	g.compare = map[string]Comparison{oldSHA + "..." + targetSHA: {Status: "ahead",
		Files: []string{"ansible/group_vars/all.yml", "docs/fleet.md"}}}
}

// A range that changes ansible/ runs fleet-ansible on the hub for every
// machine, after its drain and before its apply.
func TestAnsible_RangeRunsItBeforeEachApply(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	ansibleRange(h.gh)
	h.run.ansibleOut = map[string]string{"lap1": "PLAY [x]\nfleet-ansible: ok lap1 site.yml ok; patch: ok lap1 epoch 2026-12-20\n"}
	h.coord.poll(context.Background())

	want := []string{"hub lap1 " + targetSHA + " 0", "hub lap2 " + targetSHA + " 0", "hub hub " + targetSHA + " 1"}
	if !slices.Equal(h.run.ansibleCalls, want) {
		t.Errorf("fleet-ansible runs = %v, want %v", h.run.ansibleCalls, want)
	}
	if len(h.run.applyCalls) != 3 {
		t.Errorf("applies = %v, want one per machine", h.run.applyCalls)
	}
	wantCalls := []string{
		"ansible hub lap1 " + targetSHA + " 0", "apply lap1 " + targetSHA,
		"ansible hub lap2 " + targetSHA + " 0", "apply lap2 " + targetSHA,
		"ansible hub hub " + targetSHA + " 1", "apply hub " + targetSHA,
	}
	if !slices.Equal(h.run.calls, wantCalls) {
		t.Errorf("rollout calls = %v, want fleet-ansible before each apply: %v", h.run.calls, wantCalls)
	}
	lap1 := stateOf(t, h.coord.Snapshot(), "lap1")
	if lap1.State != StateCurrent || lap1.Ansible != "lap1 site.yml ok; patch: ok lap1 epoch 2026-12-20" {
		t.Errorf("lap1 = %s ansible %q", lap1.State, lap1.Ansible)
	}
	if got := stateOf(t, h.coord.Snapshot(), "lap2").Ansible; got != "lap2: no ansible/fleet-ansible at this commit" {
		t.Errorf("lap2 ansible = %q", got)
	}
}

// A range that leaves ansible/ alone doesn't run it.
func TestAnsible_OtherRangeSkipsIt(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	h.gh.compare = map[string]Comparison{oldSHA + "..." + targetSHA: {Status: "ahead", Files: []string{"dot_bashrc"}}}
	h.coord.poll(context.Background())
	if len(h.run.ansibleCalls) != 0 {
		t.Errorf("fleet-ansible runs = %v, want none", h.run.ansibleCalls)
	}
	if len(h.run.applyCalls) != 3 {
		t.Errorf("applies = %v", h.run.applyCalls)
	}
}

// A FAIL verdict fails the machine before its apply, pauses the rollout,
// keeps the machine drained and notifies with the verdict.
func TestAnsible_FailPausesBeforeTheApply(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	ansibleRange(h.gh)
	fail := "fleet-ansible: FAIL lap1 patch.yml: Stop here: patch failed on lap1; patch-rollback: ok lap1 undid dnf transactions 9-9"
	h.run.ansibleOut = map[string]string{"lap1": fail + "\n"}
	h.coord.poll(context.Background())

	snap := h.coord.Snapshot()
	lap1 := stateOf(t, snap, "lap1")
	if lap1.State != StateFailed || !snap.Paused {
		t.Fatalf("lap1 = %s paused %v, want failed and paused", lap1.State, snap.Paused)
	}
	if !strings.HasPrefix(lap1.LastErr, "FAIL lap1 patch.yml") || !strings.HasPrefix(lap1.Ansible, "FAIL lap1 patch.yml") {
		t.Errorf("lap1 error %q ansible %q, want the FAIL line first", lap1.LastErr, lap1.Ansible)
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applies = %v, want none after the failure", h.run.applyCalls)
	}
	if !slices.Contains(h.sched.drain, "lap1") {
		t.Errorf("drain set = %v, want lap1 kept out of placement", h.sched.drain)
	}
	if h.notes.count() != 1 || !strings.Contains(h.notes.notes[0], "fleet rollout failed on lap1 (Ansible)") {
		t.Errorf("notifications = %v", h.notes.notes)
	}
}

// A fleet with no local machine can't run fleet-ansible anywhere: the
// machine fails before its apply — the hub's bash never runs — and the
// rollout pauses with the machine drained.
func TestAnsible_NoHubFailsTheMachine(t *testing.T) {
	h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA},
		func(_ *harness, o *Options) {
			o.Machines = []dispatch.Machine{
				{Name: "lap1", SSH: "lap1", Max: 2, Enabled: true},
				{Name: "lap2", SSH: "lap2", Max: 2, Enabled: true},
			}
		})
	ansibleRange(h.gh)
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	lap1 := stateOf(t, snap, "lap1")
	if lap1.State != StateFailed || !snap.Paused {
		t.Fatalf("lap1 = %s paused %v, want failed and paused", lap1.State, snap.Paused)
	}
	if !strings.Contains(lap1.LastErr, "no local hub machine to run it from") {
		t.Errorf("lap1 error %q, want the no-hub reason", lap1.LastErr)
	}
	if !strings.HasPrefix(lap1.Ansible, "FAIL lap1: no local hub machine") {
		t.Errorf("lap1 ansible %q, want the FAIL line", lap1.Ansible)
	}
	if len(h.run.ansibleCalls) != 0 {
		t.Errorf("fleet-ansible runs = %v, want the failure before the hub runs it", h.run.ansibleCalls)
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applies = %v, want none after the failure", h.run.applyCalls)
	}
	if !slices.Contains(h.sched.drain, "lap1") {
		t.Errorf("drain set = %v, want lap1 kept out of placement", h.sched.drain)
	}
	if h.notes.count() != 1 || !strings.Contains(h.notes.notes[0], "fleet rollout failed on lap1 (Ansible)") {
		t.Errorf("notifications = %v", h.notes.notes)
	}
}

// An exec error fails the machine even when the verdict line said ok:
// the connection can drop after the verdict was printed.
func TestAnsible_ExecErrorFailsDespiteOkVerdict(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	ansibleRange(h.gh)
	h.run.ansibleOut = map[string]string{"lap1": "fleet-ansible: ok lap1 site.yml ok\n"}
	h.run.ansibleErr = map[string]error{"lap1": errors.New("ssh: connection reset by peer")}
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	lap1 := stateOf(t, snap, "lap1")
	if lap1.State != StateFailed || !snap.Paused {
		t.Fatalf("lap1 = %s paused %v, want failed and paused", lap1.State, snap.Paused)
	}
	if !strings.Contains(lap1.LastErr, "ssh: connection reset by peer") {
		t.Errorf("lap1 error %q, want the exec error in the detail", lap1.LastErr)
	}
	if lap1.Ansible != "lap1 site.yml ok" {
		t.Errorf("lap1 ansible %q, want the printed verdict kept", lap1.Ansible)
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applies = %v, want none after the failure", h.run.applyCalls)
	}
}

// The dotfiles clone path reaches the bootstrap's argv: doAnsible hands
// the coordinator's clone to the script as $3.
func TestAnsible_DotfilesCloneReachesTheBootstrap(t *testing.T) {
	h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA},
		func(_ *harness, o *Options) { o.Dotfiles = "/srv/chezmoi" })
	ansibleRange(h.gh)
	h.coord.poll(context.Background())
	if len(h.run.ansibleDotfiles) != len(h.run.ansibleCalls) {
		t.Fatalf("clone argv recorded %v for %d runs", h.run.ansibleDotfiles, len(h.run.ansibleCalls))
	}
	for _, d := range h.run.ansibleDotfiles {
		if d != "/srv/chezmoi" {
			t.Errorf("bootstrap $3 = %q, want /srv/chezmoi", d)
		}
	}
}

// probe fetches applied...target once and threads it through the drain
// reason, the ansible reason and the range summary (fleet.go).
func TestProbeComparesOncePerMachine(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	ansibleRange(h.gh)
	h.coord.poll(context.Background())
	if h.gh.compareCalls != 3 {
		t.Errorf("compare calls = %d, want one per machine", h.gh.compareCalls)
	}
}

// The deadline wrap names the bound the coordinator enforces.
func TestAnsibleTimeoutWrapNamesTheBound(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	<-ctx.Done()
	wrapped := wrapAnsibleTimeout(ctx, errors.New("signal: killed"))
	if wrapped == nil || !strings.Contains(wrapped.Error(), "fleet-ansible timed out after 3h") {
		t.Errorf("wrap = %v, want the bound named", wrapped)
	}
	if got := wrapAnsibleTimeout(context.Background(), errors.New("boom")); got == nil || got.Error() != "boom" {
		t.Errorf("wrap = %v, want the error untouched off the deadline", got)
	}
	if got := wrapAnsibleTimeout(context.Background(), nil); got != nil {
		t.Errorf("wrap = %v, want nil untouched", got)
	}
}

// Output without a verdict line fails the machine like a FAIL does:
// paused before the apply, kept drained, and notified with the detail.
func TestAnsible_NoVerdictFails(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	ansibleRange(h.gh)
	h.run.ansibleOut = map[string]string{"lap1": "Traceback (most recent call last):\n"}
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	lap1 := stateOf(t, snap, "lap1")
	if lap1.State != StateFailed || !snap.Paused {
		t.Fatalf("lap1 = %s paused %v, want failed and paused", lap1.State, snap.Paused)
	}
	if !strings.Contains(lap1.LastErr, "Traceback") {
		t.Errorf("lap1 error %q, want the output in the detail", lap1.LastErr)
	}
	if lap1.Ansible != "" {
		t.Errorf("lap1 ansible %q, want no verdict", lap1.Ansible)
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applies = %v, want none after the failure", h.run.applyCalls)
	}
	if !slices.Contains(h.sched.drain, "lap1") {
		t.Errorf("drain set = %v, want lap1 kept out of placement", h.sched.drain)
	}
	if h.notes.count() != 1 || !strings.Contains(h.notes.notes[0], "fleet rollout failed on lap1 (Ansible)") {
		t.Errorf("notifications = %v", h.notes.notes)
	}
}

// A target that isn't a full 40-hex SHA never reaches the hub's bash:
// git would take it as an option (--upload-pack=) or a ref (HEAD).
func TestAnsibleRejectsATargetThatIsntAFullSHA(t *testing.T) {
	for _, target := range []string{
		"--upload-pack=touch /tmp/pwned",
		"--output=/tmp/pwned",
		"HEAD",
		"deadbeef",
		"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		strings.Repeat("a", 41),
	} {
		h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
		h.gh.sha = target
		h.coord.poll(context.Background())
		if len(h.run.ansibleCalls) != 0 {
			t.Errorf("%q: fleet-ansible runs = %v, want the target rejected before the hub runs it", target, h.run.ansibleCalls)
		}
		snap := h.coord.Snapshot()
		if !snap.Paused {
			t.Errorf("%q: rollout not paused", target)
		}
		ms := stateOf(t, snap, "lap1")
		if ms.State != StateFailed || !strings.Contains(ms.LastErr, "not a full commit SHA") {
			t.Errorf("%q: lap1 = %s err %q", target, ms.State, ms.LastErr)
		}
	}
}

// [fleet] ansible = "off" never runs it.
func TestAnsible_Off(t *testing.T) {
	h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA},
		func(_ *harness, o *Options) { o.Config.Ansible = config.FleetAnsibleOff })
	ansibleRange(h.gh)
	h.coord.poll(context.Background())
	if len(h.run.ansibleCalls) != 0 || len(h.run.applyCalls) != 3 {
		t.Errorf("fleet-ansible runs %v, applies %v", h.run.ansibleCalls, h.run.applyCalls)
	}
}

// A machine held mid-patch keeps its reason to run Ansible across a hub
// restart, and runs it again on resume.
func TestAnsible_Persists(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	h.coord.mu.Lock()
	h.coord.target = targetSHA
	ms := h.coord.machineLocked("lap1")
	ms.State, ms.AnsibleWhy = StatePatching, "changes ansible/site.yml"
	h.coord.persistLocked()
	h.coord.mu.Unlock()

	h2 := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA})
	h2.coord.mu.Lock()
	restored := h2.coord.machineLocked("lap1")
	state, why := restored.State, restored.AnsibleWhy
	h2.coord.mu.Unlock()
	if state != StateDraining || why != "changes ansible/site.yml" {
		t.Fatalf("restored lap1 = %s ansible why %q", state, why)
	}
	h2.coord.poll(context.Background())
	if !slices.Equal(h2.run.ansibleCalls, []string{"hub lap1 " + targetSHA + " 0"}) {
		t.Errorf("fleet-ansible runs = %v", h2.run.ansibleCalls)
	}
	if st := stateOf(t, h2.coord.Snapshot(), "lap1").State; st != StateCurrent {
		t.Errorf("lap1 = %s, want current", st)
	}
}

// A fleet.json from before Ansible (no ansible_why) loads cleanly, a
// non-held machine doesn't leak one, and persistLocked omits the field
// when no machine carries a reason (state.go).
func TestAnsibleStateLegacyFleetJSON(t *testing.T) {
	dir := t.TempDir()
	legacy := `{"target":"` + targetSHA + `","paused":true,"machines":{` +
		`"lap1":{"state":"draining","error":"boom"},` +
		`"lap2":{"state":"current","ansible_why":"changes ansible/site.yml"}}}`
	if err := os.WriteFile(filepath.Join(dir, "fleet.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	snap := h.coord.Snapshot()
	if !snap.Paused || snap.Target != targetSHA {
		t.Fatalf("target %q paused %v, want the legacy file restored", snap.Target, snap.Paused)
	}
	h.coord.mu.Lock()
	if lap1 := h.coord.machineLocked("lap1"); lap1.State != StateDraining || lap1.AnsibleWhy != "" {
		t.Errorf("lap1 = %s ansible why %q, want held without a reason", lap1.State, lap1.AnsibleWhy)
	}
	if lap2 := h.coord.machineLocked("lap2"); lap2.AnsibleWhy != "" {
		t.Errorf("lap2 ansible why %q, want none leaked to a non-held machine", lap2.AnsibleWhy)
	}
	h.coord.persistLocked()
	h.coord.mu.Unlock()
	data, err := os.ReadFile(filepath.Join(dir, "fleet.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "ansible_why") {
		t.Errorf("fleet.json kept ansible_why with none set:\n%s", data)
	}
}

func TestAnsibleReason(t *testing.T) {
	for _, tc := range []struct {
		name    string
		applied string
		cmp     *Comparison
		want    string
	}{
		{"ansible change", oldSHA, &Comparison{Status: "ahead", Files: []string{"dot_bashrc", "ansible/site.yml"}}, "changes ansible/site.yml"},
		{"other change", oldSHA, &Comparison{Status: "ahead", Files: []string{"dot_bashrc", "ansible.md"}}, ""},
		{"never applied", "", nil, "no applied commit to compare"},
		{"compare fails", oldSHA, nil, "compare: compare: not found"},
		{"diverged", oldSHA, &Comparison{Status: "diverged"}, "target is diverged of the applied commit"},
		{"truncated", oldSHA, &Comparison{Status: "ahead", Truncated: true}, "too many changed files"},
	} {
		h := newHarness(t, t.TempDir(), map[string]string{})
		if tc.cmp != nil {
			h.gh.compare = map[string]Comparison{oldSHA + "..." + targetSHA: *tc.cmp}
		}
		// probe fetches the comparison once and threads it through
		// (fleet.go); the test fetches the same way.
		var cmp Comparison
		var cmpErr error
		if tc.applied != "" {
			cmp, cmpErr = h.gh.Compare(context.Background(), "acme/dotfiles", tc.applied, targetSHA)
		}
		if got := h.coord.ansibleReason(context.Background(), "lap1", tc.applied, targetSHA, cmp, cmpErr); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestParseAnsibleVerdict(t *testing.T) {
	for _, tc := range []struct {
		out, verdict string
		ok           bool
	}{
		{"x\nfleet-ansible: ok lap1 site.yml ok\n\n", "lap1 site.yml ok", true},
		{"fleet-ansible: FAIL lap1 site.yml: boom\n", "FAIL lap1 site.yml: boom", false},
		{"fleet-ansible: ok lap1\nnoise\n", "", false},
		{"", "", false},
	} {
		v, ok := parseAnsibleVerdict(tc.out)
		if v != tc.verdict || ok != tc.ok {
			t.Errorf("%q: got %q %v, want %q %v", tc.out, v, ok, tc.verdict, tc.ok)
		}
	}
}
