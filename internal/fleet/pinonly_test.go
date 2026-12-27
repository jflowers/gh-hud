package fleet

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
)

const miseBefore = `# Fleet toolchain
[tools]
go = "1.26.5"
herdr = "0.9.5"
"go:github.com/unbound-force/dewey/v3" = "3.16.3"

[settings]
experimental = true
`

func TestPinOnlyChange(t *testing.T) {
	for _, tc := range []struct {
		name, after, want string
	}{
		{"a pin bump", strings.Replace(miseBefore, `"3.16.3"`, `"3.16.4"`, 1), ""},
		{"unchanged", miseBefore, ""},
		{"a comment", strings.Replace(miseBefore, "# Fleet toolchain", "# The fleet's toolchain", 1), ""},
		{"a tool added to [tools]", strings.Replace(miseBefore, "[tools]\n", "[tools]\njq = \"1.8.2\"\n", 1), ""},
		{"herdr", strings.Replace(miseBefore, `"0.9.5"`, `"0.9.6"`, 1), "herdr pin changed (restarts its server)"},
		{"a setting", strings.Replace(miseBefore, "experimental = true", "experimental = false", 1), "mise config changes more than [tools] (settings)"},
		{"an env table", miseBefore + "\n[env]\nFOO = \"1\"\n", "mise config changes more than [tools] (env)"},
		{"broken", "[tools\n", "mise config at the target doesn't parse"},
	} {
		if got := pinOnlyChange([]byte(miseBefore), []byte(tc.after)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

const fleetApplyNew = "#!/bin/bash\n[ -n \"${FLEET_APPLY_UNDRAINED:-}\" ] && refresh=never\n"

// pinOnlyRange makes oldSHA...targetSHA a range that only bumps dewey's
// pin, with a fleet-apply at oldSHA that reads FLEET_APPLY_UNDRAINED.
func pinOnlyRange(g *fakeGH) {
	g.compare = map[string]Comparison{oldSHA + "..." + targetSHA: {Status: "ahead", Files: []string{misePinFile}}}
	g.files = map[string]string{
		oldSHA + ":" + misePinFile:    miseBefore,
		targetSHA + ":" + misePinFile: strings.Replace(miseBefore, `"3.16.3"`, `"3.16.4"`, 1),
		oldSHA + ":" + fleetApplyFile: fleetApplyNew,
	}
}

// A pin-only range applies on every machine with its agents still
// running, through FLEET_APPLY_UNDRAINED=1.
func TestPinOnlyRangeSkipsTheDrain(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	pinOnlyRange(h.gh)
	for _, m := range []string{"lap1", "lap2", "hub"} {
		h.sched.live[m] = liveCount{records: 2, agents: 3, ok: true}
	}
	h.coord.poll(context.Background())

	for _, ms := range h.coord.Snapshot().Machines {
		if ms.State != StateCurrent || ms.NoDrain || ms.DrainWhy != "" {
			t.Errorf("%s = %s no-drain %v why %q, want current", ms.Name, ms.State, ms.NoDrain, ms.DrainWhy)
		}
	}
	want := []string{"lap1 " + undrainedEnv + "=1", "lap2 " + undrainedEnv + "=1", "hub " + undrainedEnv + "=1"}
	if !slices.Equal(h.run.envCalls, want) {
		t.Errorf("env = %v, want %v", h.run.envCalls, want)
	}
	if len(h.run.applyCalls) != 3 {
		t.Errorf("applies = %v", h.run.applyCalls)
	}
	if len(h.sched.drain) != 0 {
		t.Errorf("drain set after the rollout = %v", h.sched.drain)
	}
}

// While it applies, a pin-only machine takes no new agents and shows
// "(pins)"; a range that isn't pin-only drains and says why.
func TestPinOnlyStateAndDrainWhy(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	pinOnlyRange(h.gh)
	h.coord.mu.Lock()
	h.coord.target = targetSHA
	h.coord.mu.Unlock()
	if h.coord.doProbe(context.Background(), "lap1") {
		t.Fatal("probe waits")
	}
	ms := stateOf(t, h.coord.Snapshot(), "lap1")
	if ms.State != StateDraining || !ms.NoDrain || ms.StateText() != "draining (pins)" {
		t.Errorf("lap1 = %s %q no-drain %v", ms.State, ms.StateText(), ms.NoDrain)
	}
	if !slices.Contains(h.sched.drain, "lap1") {
		t.Errorf("lap1 takes new agents mid-apply (drain %v)", h.sched.drain)
	}

	h.gh.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead",
		Files: []string{misePinFile, "dot_config/opencode/opencode.jsonc.tmpl", "run_after_40-opencode-plugins.sh.tmpl"}}
	h.coord.doProbe(context.Background(), "lap2")
	ms = stateOf(t, h.coord.Snapshot(), "lap2")
	if ms.NoDrain || ms.DrainWhy != "changes dot_config/opencode/opencode.jsonc.tmpl and 1 more files" || ms.StateText() != "draining" {
		t.Errorf("lap2 = %q no-drain %v why %q", ms.StateText(), ms.NoDrain, ms.DrainWhy)
	}
}

// Whatever the check can't establish drains.
func TestDrainReason(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		edit func(*fakeGH, *Options)
		base string
		want string
	}{
		{"pin-only", nil, oldSHA, ""},
		{"never applied", nil, "", "no applied commit to compare"},
		{"drain always", func(_ *fakeGH, o *Options) { o.Config.Drain = config.FleetDrainAlways }, oldSHA, `drain = "always"`},
		{"diverged", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "diverged", Files: []string{misePinFile}}
		}, oldSHA, "target is diverged of the applied commit"},
		{"too many files", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{misePinFile}, Truncated: true}
		}, oldSHA, "too many changed files"},
		{"old fleet-apply", func(g *fakeGH, _ *Options) {
			g.files[oldSHA+":"+fleetApplyFile] = "#!/bin/bash\nchezmoi apply\n"
		}, oldSHA, "the machine's fleet-apply predates undrained applies"},
		{"compare fails", func(g *fakeGH, _ *Options) { g.compare = nil }, oldSHA, "compare: compare: not found"},
		{"gh-hud config only", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{"dot_config/gh-hud/config.toml"}}
			delete(g.files, oldSHA+":"+misePinFile) // not read: the range doesn't touch it
			delete(g.files, targetSHA+":"+misePinFile)
		}, oldSHA, ""},
		{"gh-hud config and pins", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{"dot_config/gh-hud/config.toml", misePinFile}}
		}, oldSHA, ""},
		{"gh-hud config and herdr", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{"dot_config/gh-hud/config.toml", misePinFile}}
			g.files[targetSHA+":"+misePinFile] = strings.Replace(miseBefore, `"0.9.5"`, `"0.9.6"`, 1)
		}, oldSHA, "herdr pin changed (restarts its server)"},
		{"gh-hud config and another file", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead",
				Files: []string{"dot_config/gh-hud/config.toml", "run_after_40-opencode-plugins.sh.tmpl"}}
		}, oldSHA, "changes run_after_40-opencode-plugins.sh.tmpl"},
		{"gh-hud config, old fleet-apply", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{"dot_config/gh-hud/config.toml"}}
			g.files[oldSHA+":"+fleetApplyFile] = "#!/bin/bash\nchezmoi apply\n"
		}, oldSHA, "the machine's fleet-apply predates undrained applies"},
		{"no files", func(g *fakeGH, _ *Options) {
			g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead"}
		}, oldSHA, "no files changed"},
		{"herdr", func(g *fakeGH, _ *Options) {
			g.files[targetSHA+":"+misePinFile] = strings.Replace(miseBefore, `"0.9.5"`, `"0.9.6"`, 1)
		}, oldSHA, "herdr pin changed (restarts its server)"},
	} {
		h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": oldSHA}, func(h *harness, o *Options) {
			pinOnlyRange(h.gh)
			if tc.edit != nil {
				tc.edit(h.gh, o)
			}
		})
		// probe fetches the comparison once and threads it through
		// (fleet.go); the test fetches the same way.
		var cmp Comparison
		var cmpErr error
		if tc.base != "" {
			cmp, cmpErr = h.gh.Compare(ctx, "acme/dotfiles", tc.base, targetSHA)
		}
		if got := h.coord.drainReason(ctx, "lap1", tc.base, targetSHA, cmp, cmpErr); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A machine held mid pin-only apply resumes without a drain after a hub
// restart.
func TestPinOnlyPersists(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	h.coord.mu.Lock()
	h.coord.target = targetSHA
	ms := h.coord.machineLocked("lap1")
	ms.State, ms.NoDrain = StateApplying, true
	h.coord.persistLocked()
	h.coord.mu.Unlock()

	h2 := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": targetSHA, "hub": targetSHA})
	h2.sched.live["lap1"] = liveCount{agents: 1, ok: true}
	if ms := h2.coord.machineLocked("lap1"); ms.State != StateDraining || !ms.NoDrain {
		t.Fatalf("restored lap1 = %s no-drain %v", ms.State, ms.NoDrain)
	}
	h2.coord.poll(context.Background())
	if st := stateOf(t, h2.coord.Snapshot(), "lap1").State; st != StateCurrent {
		t.Errorf("lap1 = %s, want current with its agent running", st)
	}
}
