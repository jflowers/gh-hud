package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// testRipwireInfo is a mise install as it is on a Linux worker: the
// longest path the pane line must carry.
var testRipwireInfo = ripwireInfo{
	Workflow:   "/home/jflowers/.local/share/mise/installs/github-redhat-et-ripwire/0.7.2/hooks/ripwire-workflow.md",
	Version:    "0.7.2",
	LegendSeen: true,
}

func trialOn(exclude ...string) Options {
	return Options{RipwireTrial: config.RipwireTrialConfig{Enabled: true, Exclude: exclude}}
}

// TestRipwireArm: the arm is a pure function of the ref, so every task on
// one PR lands in the same arm; both arms get work; the trial is off by
// default and skips excluded work and lean runs.
func TestRipwireArm(t *testing.T) {
	o := trialOn()
	seen := map[string]int{}
	for n := 1; n <= 200; n++ {
		it := model.Item{Repo: "acme/r", Num: n}
		arm := ripwireArm(o, TaskReview, it)
		for _, task := range []Task{TaskFeedback, TaskIssue, TaskCI, TaskRebase} {
			if got := ripwireArm(o, task, it); got != arm {
				t.Fatalf("%s: %s is in %q, review in %q", it.Ref(), task, got, arm)
			}
		}
		seen[arm]++
	}
	if seen[armControl] < 70 || seen[armRipwire] < 70 || len(seen) != 2 {
		t.Fatalf("arms over 200 refs = %v, want a rough half each", seen)
	}

	it := model.Item{Repo: "acme/r", Num: 7}
	if got := ripwireArm(Options{}, TaskReview, it); got != "" {
		t.Errorf("trial off: arm %q", got)
	}
	for _, x := range []string{"acme/r", "ACME", "review"} {
		if got := ripwireArm(trialOn(x), TaskReview, it); got != "" {
			t.Errorf("exclude %q: arm %q", x, got)
		}
	}
	if got := ripwireArm(trialOn("feedback", "other/r"), TaskReview, it); got == "" {
		t.Error("an exclusion of other work took this run out")
	}
	if got := ripwireArm(o, Task("issue@claude"), it); got != "" {
		t.Errorf("lean run: arm %q", got)
	}
}

func TestParseRipwireInfo(t *testing.T) {
	got, err := parseRipwireInfo("/x/hooks/ripwire-workflow.md\nripwire 0.7.2 (Release, GNU 14.2.1)\n1\n")
	if err != nil || got != (ripwireInfo{Workflow: "/x/hooks/ripwire-workflow.md", Version: "0.7.2", LegendSeen: true}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = parseRipwireInfo("/x/w.md\n\n0\n")
	if err != nil || got.Version != "" || got.LegendSeen {
		t.Fatalf("no version: got %+v, %v", got, err)
	}
	for _, bad := range []string{"", "oops\n", "relative.md\nripwire 1\n0\n"} {
		if _, err := parseRipwireInfo(bad); err == nil {
			t.Errorf("parseRipwireInfo(%q) accepted", bad)
		}
	}
}

// TestPrepareRipwire runs the script against a stand-in mise: it finds
// the workflow file, the version and the plugin, and refuses a machine
// without the file.
func TestPrepareRipwire(t *testing.T) {
	home, bin, inst := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeExec(t, filepath.Join(bin, "mise"), fmt.Sprintf("#!/bin/sh\n[ \"$1 $2\" = 'where github:redhat-et/ripwire' ] && echo %s\n", inst))
	writeExec(t, filepath.Join(inst, "ripwire"), "#!/bin/sh\necho 'ripwire 0.7.2 (Release)'\n")
	m := newTestDispatcher(t, "refuse").localMachine()

	if _, err := prepareRipwire(context.Background(), m); err == nil || !strings.Contains(err.Error(), "ripwire-workflow.md") {
		t.Fatalf("no workflow file: err = %v", err)
	}
	wf := filepath.Join(inst, "hooks", "ripwire-workflow.md")
	if err := os.MkdirAll(filepath.Dir(wf), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, wf, "ripwire is on PATH\n")
	got, err := prepareRipwire(context.Background(), m)
	if err != nil || got != (ripwireInfo{Workflow: wf, Version: "0.7.2"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	plug := filepath.Join(home, ".config/opencode/plugin/ripwire-legend-seen.js")
	if err := os.MkdirAll(filepath.Dir(plug), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, plug, "")
	if got, err := prepareRipwire(context.Background(), m); err != nil || !got.LegendSeen {
		t.Fatalf("with the plugin: got %+v, %v", got, err)
	}
}

func writeExec(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestPaneSetupRipwire: the pane's shell ends up with one instructions
// array holding the org rule and the workflow file, and the arm's
// RIPWIRE_LEGEND_SEEN.
func TestPaneSetupRipwire(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	odd := testRipwireInfo
	odd.Workflow = `/opt/it's "odd" $x\` + "`" + `/ripwire-workflow.md`
	for _, c := range []struct {
		arm    string
		info   ripwireInfo
		instrs []string
		legend string
	}{
		{armRipwire, testRipwireInfo, []string{filepath.Join(home, filepath.FromSlash(orgRulesRel)), testRipwireInfo.Workflow}, "1"},
		{armRipwire, odd, []string{filepath.Join(home, filepath.FromSlash(orgRulesRel)), odd.Workflow}, "1"},
		{armControl, testRipwireInfo, []string{filepath.Join(home, filepath.FromSlash(orgRulesRel))}, "0"},
	} {
		setup := orgRulesSetup.withRipwire(c.arm, c.info)
		line := strings.Replace(paneSetup(false, setup), "echo ghhud-$RANDOM-ready", `printf '%s\n%s' "$OPENCODE_CONFIG_CONTENT" "$RIPWIRE_LEGEND_SEEN"`, 1)
		out, err := exec.Command("sh", "-c", line).Output()
		if err != nil {
			t.Fatalf("%s: pane setup: %v", c.arm, err)
		}
		cfgJSON, legend, _ := strings.Cut(string(out), "\n")
		var cfg struct {
			Instructions []string `json:"instructions"`
		}
		if err := json.Unmarshal([]byte(cfgJSON), &cfg); err != nil {
			t.Fatalf("%s: OPENCODE_CONFIG_CONTENT = %q: %v", c.arm, cfgJSON, err)
		}
		if !slices.Equal(cfg.Instructions, c.instrs) || legend != c.legend {
			t.Errorf("%s: instructions %q legend %q; want %q %q", c.arm, cfg.Instructions, legend, c.instrs, c.legend)
		}

		env, err := setup.localEnv()
		if err != nil {
			t.Fatal(err)
		}
		var local struct {
			Instructions []string `json:"instructions"`
		}
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, "OPENCODE_CONFIG_CONTENT="); ok {
				if err := json.Unmarshal([]byte(v), &local); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !slices.Equal(local.Instructions, c.instrs) || !slices.Contains(env, "RIPWIRE_LEGEND_SEEN="+c.legend) {
			t.Errorf("%s: local env %q", c.arm, env)
		}
	}
	if x := (agentSetup{}).paneExports(); x != "" {
		t.Errorf("empty setup exports %q", x)
	}
	if env, err := (agentSetup{}).localEnv(); err != nil || len(env) != 0 {
		t.Errorf("empty setup env %q, %v", env, err)
	}
}

// TestDispatchIn_RipwireTrialGate: the trial gate sits inside DispatchIn,
// ahead of the record and the launch. An armed dispatch probes ripwire on
// the machine it is about to use and carries the arm, the version and the
// legend into the record and the child env; an excluded repo never probes;
// a failing probe aborts the dispatch, leaving no record and no launch.
func TestDispatchIn_RipwireTrialGate(t *testing.T) {
	// The arm is a pure function of the ref, so find a ref per arm now
	// instead of hard-coding numbers the salt would own.
	refR, refC := 0, 0
	for n := 1; refR == 0 || refC == 0; n++ {
		switch ripwireArm(trialOn(), TaskIssue, model.Item{Repo: "acme/r", Num: n}) {
		case armRipwire:
			refR = n
		case armControl:
			refC = n
		}
	}

	// One opencode stub answers every invocation: it records the env the
	// child received on run, answers the version probe, and leaves session
	// list empty so the run finishes fast. The sentinel legend proves what
	// the child inherited when no arm appended its override.
	out, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	envPath := filepath.Join(out, "env")
	writeExec(t, filepath.Join(bin, "opencode"), fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = run ]; then env > %s; fi\nif [ \"$1\" = --version ]; then echo 'opencode 1.2.3'; fi\nexit 0\n", shellQuote(envPath)))
	t.Setenv("RIPWIRE_LEGEND_SEEN", "outside-the-trial")
	// This test may itself run inside an armed session, so an inherited
	// OPENCODE_CONFIG_CONTENT must not fake an unarmed child env.
	if v, ok := os.LookupEnv("OPENCODE_CONFIG_CONTENT"); ok {
		os.Unsetenv("OPENCODE_CONFIG_CONTENT")
		t.Cleanup(func() { os.Setenv("OPENCODE_CONFIG_CONTENT", v) })
	}
	ocOnce, ocBin = sync.Once{}, ""
	t.Cleanup(func() { ocOnce, ocBin = sync.Once{}, "" })

	// gate dispatches one issue through the trial gate and returns the
	// dispatcher, the dispatched record and the env the child received.
	gate := func(t *testing.T, exclude []string, num int, probe func(context.Context, Machine) (ripwireInfo, error)) (*Dispatcher, Record, string) {
		t.Helper()
		_, work := setupClone(t)
		d := newTestDispatcher(t, "refuse")
		d.opts.RipwireTrial = config.RipwireTrialConfig{Enabled: true, Exclude: exclude}
		d.opts.Runner = "local"
		d.opts.Tasks = map[string]config.TaskConfig{"issue": {Command: "/uf.triage-issue {num}"}}
		if probe != nil {
			d.prepareRipwire = probe
		}
		d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) {
			return nil, nil
		}
		it := model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: num}
		co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}
		rec, err := d.DispatchIn(context.Background(), TaskIssue, it, d.localMachine(), co, false)
		if err != nil {
			t.Fatalf("dispatch: %v", err)
		}
		waitRun(t, d)
		env, err := os.ReadFile(envPath)
		if err != nil {
			t.Fatalf("child env: %v", err)
		}
		return d, rec, string(env)
	}

	t.Run("ripwire arm", func(t *testing.T) {
		var probed []Machine
		d, rec, env := gate(t, nil, refR, func(_ context.Context, m Machine) (ripwireInfo, error) {
			probed = append(probed, m)
			return testRipwireInfo, nil
		})
		if len(probed) != 1 || probed[0].Name != config.HubMachine {
			t.Fatalf("probed machines %v, want one %s", probed, config.HubMachine)
		}
		if rec.Arm != armRipwire || rec.Ripwire != testRipwireInfo.Version || !rec.LegendSeen {
			t.Errorf("record arm %q ripwire %q legend %v", rec.Arm, rec.Ripwire, rec.LegendSeen)
		}
		for _, want := range []string{"RIPWIRE_LEGEND_SEEN=1\n", testRipwireInfo.Workflow, "OPENCODE_CONFIG_CONTENT="} {
			if !strings.Contains(env, want) {
				t.Errorf("child env missing %q:\n%s", want, env)
			}
		}
		runs := d.Runs(context.Background())
		if len(runs) != 1 || runs[0].Arm != armRipwire || runs[0].Ripwire != testRipwireInfo.Version || !runs[0].LegendSeen {
			t.Errorf("runs %+v", runs)
		}
	})

	t.Run("control arm", func(t *testing.T) {
		var probed []Machine
		d, rec, env := gate(t, nil, refC, func(_ context.Context, m Machine) (ripwireInfo, error) {
			probed = append(probed, m)
			return testRipwireInfo, nil
		})
		if len(probed) != 1 {
			t.Fatalf("probe calls = %d, want 1", len(probed))
		}
		if rec.Arm != armControl || rec.Ripwire != testRipwireInfo.Version || !rec.LegendSeen {
			t.Errorf("record arm %q ripwire %q legend %v", rec.Arm, rec.Ripwire, rec.LegendSeen)
		}
		if !strings.Contains(env, "RIPWIRE_LEGEND_SEEN=0\n") || strings.Contains(env, "OPENCODE_CONFIG_CONTENT=") {
			t.Errorf("control child env wrong:\n%s", env)
		}
		if runs := d.Runs(context.Background()); len(runs) != 1 || runs[0].Arm != armControl {
			t.Errorf("runs %+v", runs)
		}
	})

	t.Run("excluded repo never arms", func(t *testing.T) {
		d, rec, env := gate(t, []string{"acme/r"}, refR, func(context.Context, Machine) (ripwireInfo, error) {
			t.Error("the probe ran on an excluded repo")
			return ripwireInfo{}, nil
		})
		if rec.Arm != "" || rec.Ripwire != "" || rec.LegendSeen {
			t.Errorf("unarmed record arm %q ripwire %q legend %v", rec.Arm, rec.Ripwire, rec.LegendSeen)
		}
		if !strings.Contains(env, "RIPWIRE_LEGEND_SEEN=outside-the-trial\n") || strings.Contains(env, "RIPWIRE_LEGEND_SEEN=1") || strings.Contains(env, "RIPWIRE_LEGEND_SEEN=0") || strings.Contains(env, "OPENCODE_CONFIG_CONTENT=") {
			t.Errorf("unarmed child env wrong:\n%s", env)
		}
		if runs := d.Runs(context.Background()); len(runs) != 1 || runs[0].Arm != "" {
			t.Errorf("runs %+v", runs)
		}
	})

	t.Run("probe failure aborts the dispatch", func(t *testing.T) {
		_, work := setupClone(t)
		d := newTestDispatcher(t, "refuse")
		d.opts.RipwireTrial = config.RipwireTrialConfig{Enabled: true}
		d.opts.Runner = "local"
		d.opts.Tasks = map[string]config.TaskConfig{"issue": {Command: "/uf.triage-issue {num}"}}
		calls := 0
		d.prepareRipwire = func(context.Context, Machine) (ripwireInfo, error) {
			calls++
			return ripwireInfo{}, errors.New("no ripwire on this machine")
		}
		it := model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: refR}
		co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}
		if _, err := d.DispatchIn(context.Background(), TaskIssue, it, d.localMachine(), co, false); err == nil || !strings.Contains(err.Error(), "no ripwire on this machine") {
			t.Fatalf("err = %v, want the probe error", err)
		}
		if calls != 1 {
			t.Errorf("probe calls = %d, want 1", calls)
		}
		if recs := d.snapshot(); len(recs) != 0 {
			t.Errorf("aborted dispatch left %d records", len(recs))
		}
		for _, ev := range d.CheckoutHistory() {
			if ev.Kind == EventLaunch {
				t.Errorf("aborted dispatch launched: %+v", ev)
			}
		}
	})
}
