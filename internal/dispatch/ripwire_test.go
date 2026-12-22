package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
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
