package fleet

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// What lap1's and the hub's node_exporters served on 2026-12-20, trimmed.
const workerMetrics = `# HELP node_os_info A metric with a constant '1' value labeled by build_id, id, id_like, image_id, image_version, name, pretty_name, variant, variant_id, version, version_codename, version_id.
# TYPE node_os_info gauge
node_os_info{build_id="",id="fedora",id_like="",image_id="",image_version="",name="Fedora Linux",pretty_name="Fedora Linux 44 (Workstation Edition)",variant="Workstation Edition",variant_id="workstation",version="44 (Workstation Edition)",version_codename="",version_id="44"} 1
node_load1 0.42
fleet_updates_pending{kind="all",source="dnf"} 12
fleet_updates_pending{kind="security",source="dnf"} 3
fleet_reboot_required 1
fleet_kernel_info{newest="7.3.9-200.fc44.x86_64",running="7.3.9-200.fc44.x86_64"} 1
fleet_last_patched_timestamp_seconds 1.797800772e+09
fleet_patch_epoch_info{epoch="2026-12-20"} 1
fleet_patch_last_run_success 1
fleet_patch_last_rollback_success 1
fleet_patch_versionlock_entries 0
`

const macMetrics = `fleet_last_patched_timestamp_seconds 1.79779169e+09
fleet_os_info{build="25G429",name="macOS",version="26.7.4"} 1
fleet_patch_last_run_success 1
fleet_updates_pending{kind="all",source="brew"} 2
fleet_updates_pending{kind="all",source="softwareupdate"} 1
fleet_updates_restart_pending{source="softwareupdate"} 1
`

func TestPatchStateOf_Worker(t *testing.T) {
	now := time.Unix(1797800800, 0)
	p := patchStateOf(parseMetrics(workerMetrics), now)
	want := PatchState{OS: "Fedora Linux 44", Pending: 12, Security: 3, MacOS: -1, Reboot: true,
		LastPatched: time.Unix(1797800772, 0), Epoch: "2026-12-20", Read: now}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("patchStateOf =\n%+v\nwant\n%+v", p, want)
	}
	if got := p.Summary(now); got != "12 pending (3 security) · reboot · patched just now" {
		t.Errorf("Summary = %q", got)
	}
}

func TestPatchStateOf_Mac(t *testing.T) {
	now := time.Unix(1797791690+3*86400, 0)
	p := patchStateOf(parseMetrics(macMetrics), now)
	want := PatchState{OS: "macOS 26.7.4", Pending: 3, Security: -1, MacOS: 1, Reboot: true,
		LastPatched: time.Unix(1797791690, 0), Read: now}
	if !reflect.DeepEqual(p, want) {
		t.Errorf("patchStateOf =\n%+v\nwant\n%+v", p, want)
	}
	if got := p.Summary(now); got != "3 pending · reboot · patched 3d ago" {
		t.Errorf("Summary = %q", got)
	}
}

func TestParseSample_Edges(t *testing.T) {
	cases := map[string]struct {
		ok    bool
		name  string
		label string
		value float64
	}{
		`fleet_x 1`:                         {true, "fleet_x", "", 1},
		`fleet_x{a="b"} 2 1700000000000`:    {true, "fleet_x", "b", 2},
		`fleet_x{a="q\"},z"} 3`:             {true, "fleet_x", `q"},z`, 3},
		`fleet_x{a="b"`:                     {false, "", "", 0},
		`fleet_x NaN`:                       {false, "", "", 0},
		`fleet_x{a="b"}`:                    {false, "", "", 0},
		`fleet_last_patched 1.79779169e+09`: {true, "fleet_last_patched", "", 1.79779169e+09},
	}
	for line, want := range cases {
		m, ok := parseSample(line)
		if ok != want.ok {
			t.Errorf("%s: ok = %v", line, ok)
			continue
		}
		if ok && (m.name != want.name || m.labels["a"] != want.label || m.value != want.value) {
			t.Errorf("%s: %+v", line, m)
		}
	}
}

// A condition becomes a concern only once it has held for its rule's
// "for", and its clock survives a hub restart (fleet.json).
func TestPatchState_ConcernAfterThreshold(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA})
	h.run.metricsOut = map[string]string{"lap1": workerMetrics}
	h.clock.now = time.Unix(1797800800, 0)
	ctx := context.Background()

	h.coord.readPatchStates(ctx)
	if c := h.coord.Snapshot().PatchConcerns(); len(c) != 0 {
		t.Fatalf("concerns on first sight: %v", c)
	}

	h.clock.now = h.clock.now.Add(3*24*time.Hour + time.Minute)
	h.coord.readPatchStates(ctx)
	got := h.coord.Snapshot().PatchConcerns()
	if len(got) != 1 || got[0].Machine != "lap1" || !reflect.DeepEqual(got[0].Concerns, []string{"reboot pending for 3 days"}) {
		t.Fatalf("after 3 days: %+v", got)
	}

	// A restart keeps the first-seen times.
	h2 := newHarness(t, dir, map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA})
	h2.run.metricsOut = h.run.metricsOut
	h2.clock.now = h.clock.now.Add(4 * 24 * time.Hour)
	h2.coord.readPatchStates(ctx)
	got = h2.coord.Snapshot().PatchConcerns()
	want := []string{"3 security updates pending for 7 days", "reboot pending for 7 days"}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Concerns, want) {
		t.Fatalf("after a restart: %+v", got)
	}

	// Patched: the conditions clear, and with them their clocks.
	h2.run.metricsOut["lap1"] = strings.NewReplacer(`source="dnf"} 12`, `source="dnf"} 0`,
		`source="dnf"} 3`, `source="dnf"} 0`, "fleet_reboot_required 1", "fleet_reboot_required 0").Replace(workerMetrics)
	h2.coord.readPatchStates(ctx)
	if c := h2.coord.Snapshot().PatchConcerns(); len(c) != 0 {
		t.Fatalf("after patching: %v", c)
	}
	h2.coord.mu.Lock()
	since := len(h2.coord.machineLocked("lap1").PatchSince)
	h2.coord.mu.Unlock()
	if since != 0 {
		t.Errorf("PatchSince kept %d conditions", since)
	}
}

// A failed run or rollback, and a stale last patch, need no wait.
func TestConcerns_Immediate(t *testing.T) {
	now := time.Unix(1797800800, 0)
	p := PatchState{Pending: 0, Security: 0, MacOS: -1, RunFailed: true, RollbackFailed: true,
		LastPatched: now.Add(-20 * 24 * time.Hour)}
	got := concerns(p, nil, now)
	want := []string{"patch rollback failed", "last patch run failed", "last patched 20 days ago"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("concerns = %q, want %q", got, want)
	}
}

// A machine that can't be read keeps what was read before and says why.
func TestPatchState_ReadFailureKeepsTheLastRead(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA})
	h.run.metricsOut = map[string]string{"lap1": workerMetrics}
	h.run.metricsErr = map[string]error{}
	ctx := context.Background()
	h.coord.readPatchStates(ctx)
	h.run.metricsErr["lap1"] = errors.New("exit status 7")
	h.coord.readPatchStates(ctx)
	var lap1 MachineStatus
	for _, m := range h.coord.Snapshot().Machines {
		if m.Name == "lap1" {
			lap1 = m
		}
	}
	if lap1.Patch.Pending != 12 || !strings.Contains(lap1.Patch.Err, "Failed to connect") {
		t.Errorf("lap1 patch = %+v", lap1.Patch)
	}
}
