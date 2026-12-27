package fleet

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const fleetApplyPlans = fleetApplyNew + "case \"$1\" in\n--plan)\n\tplan \"$2\" ;;\nesac\n"

// planned is fleet-apply --plan's output for oldSHA to targetSHA.
func planned(changes ...string) string {
	var b strings.Builder
	for _, ch := range changes {
		b.WriteString("plan: " + ch + "\n")
	}
	return b.String() + "fleet-apply: plan " + oldSHA + " " + targetSHA + " " + string(rune('0'+len(changes))) + "\n"
}

// mixedRange is pinOnlyRange with files no worker gets, a script for
// another host and a gateway playbook, and a fleet-apply that can plan.
func mixedRange(g *fakeGH) {
	pinOnlyRange(g)
	g.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{
		"ansible/pfsense.yml", "docs/fleet.md", misePinFile, "run_onchange_after_42-get-out-server.sh.tmpl"}}
	g.files[oldSHA+":"+fleetApplyFile] = fleetApplyPlans
}

func TestParsePlan(t *testing.T) {
	for _, tc := range []struct {
		name, out string
		want      []string
		err       string
	}{
		{"changes", planned("file .config/a b", "script 20-mise-install.sh"), []string{"file .config/a b", "script 20-mise-install.sh"}, ""},
		{"none", planned(), nil, ""},
		{"noise before", "motd\n" + planned("file x"), []string{"file x"}, ""},
		{"a failure", "fleet-apply: FAIL git fetch\n", nil, "git fetch"},
		{"nothing", "", nil, "no verdict for this range"},
		{"an apply's verdict", "fleet-apply: ok " + targetSHA + "\n", nil, "no verdict for this range"},
		{"another target", "fleet-apply: plan " + oldSHA + " " + nextSHA + " 0\n", nil, "no verdict for this range"},
		{"another applied commit", "fleet-apply: plan " + nextSHA + " " + targetSHA + " 0\n", nil, "no verdict for this range"},
		{"a change lost", "fleet-apply: plan " + oldSHA + " " + targetSHA + " 1\n", nil, "lists 0 changes, says 1"},
		{"no count", "fleet-apply: plan " + oldSHA + " " + targetSHA + " x\n", nil, "lists 0 changes, says x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePlan(tc.out, oldSHA, targetSHA)
			msg := ""
			if err != nil {
				msg = err.Error()
			}
			if !slices.Equal(got, tc.want) || msg != tc.err {
				t.Errorf("got %q, %q; want %q, %q", got, msg, tc.want, tc.err)
			}
		})
	}
}

// When the changed paths don't clear a range, what changes on the machine
// decides; without a usable plan it drains.
func TestDrainReason_AsksTheMachine(t *testing.T) {
	const pathsWhy = "changes ansible/pfsense.yml and 2 more files"
	pins := planned("file .config/mise/config.toml", "script 20-mise-install.sh")
	for _, tc := range []struct {
		name  string
		plan  string
		edit  func(*harness)
		base  string
		want  string
		asked bool
	}{
		{name: "nothing changes there", plan: planned(), asked: true},
		{name: "only pins", plan: pins, asked: true},
		{name: "gh-hud's config", plan: planned("file .config/gh-hud/config.toml"), asked: true},
		{name: "a file agents read", plan: planned("file .config/opencode/opencode.jsonc", "script 41-x.sh"),
			want: "changes .config/opencode/opencode.jsonc and 1 more files", asked: true},
		{name: "herdr among the pins", plan: pins, edit: func(h *harness) {
			h.gh.files[targetSHA+":"+misePinFile] = strings.Replace(miseBefore, `"0.9.5"`, `"0.9.6"`, 1)
		}, want: "herdr pin changed (restarts its server)", asked: true},
		{name: "the install script itself", plan: pins, edit: func(h *harness) {
			h.gh.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{misePinFile, miseInstallFile}}
		}, want: "changes 20-mise-install.sh", asked: true},
		{name: "the plan fails", plan: "fleet-apply: FAIL cannot render x\n", edit: func(h *harness) {
			h.run.planErr = map[string]error{"lap1": errors.New("exit status 1")}
		}, want: "can't plan it: cannot render x", asked: true},
		{name: "ssh fails", edit: func(h *harness) {
			h.run.planErr = map[string]error{"lap1": errors.New("ssh: timed out")}
		}, want: "can't plan it: ssh: timed out", asked: true},
		{name: "a verdict, then a failure", plan: planned(), edit: func(h *harness) {
			h.run.planErr = map[string]error{"lap1": errors.New("exit status 255")}
		}, want: "can't plan it: exit status 255", asked: true},
		{name: "a fleet-apply without --plan", plan: planned(), edit: func(h *harness) {
			h.gh.files[oldSHA+":"+fleetApplyFile] = fleetApplyNew
		}, want: pathsWhy},
		{name: "an unreadable fleet-apply", plan: planned(), edit: func(h *harness) {
			delete(h.gh.files, oldSHA+":"+fleetApplyFile)
		}, want: pathsWhy},
		{name: "not a full sha", plan: planned(), base: "HEAD", edit: func(h *harness) {
			h.gh.compare["HEAD..."+targetSHA] = h.gh.compare[oldSHA+"..."+targetSHA]
			h.gh.files["HEAD:"+fleetApplyFile] = fleetApplyPlans
		}, want: "can't plan it: not a full commit SHA"},
		{name: "paths that clear it alone", plan: planned("file x"), edit: func(h *harness) {
			h.gh.compare[oldSHA+"..."+targetSHA] = Comparison{Status: "ahead", Files: []string{misePinFile}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			h := newHarness(t, t.TempDir(), map[string]string{})
			mixedRange(h.gh)
			if tc.plan != "" {
				h.run.planOut = map[string]string{"lap1": tc.plan}
			}
			if tc.edit != nil {
				tc.edit(h)
			}
			base := tc.base
			if base == "" {
				base = oldSHA
			}
			cmp, err := h.gh.Compare(ctx, "acme/dotfiles", base, targetSHA)
			if err != nil {
				t.Fatal(err)
			}
			if got := h.coord.drainReason(ctx, "lap1", base, targetSHA, cmp, nil); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			var want []string
			if tc.asked {
				want = []string{"lap1 " + targetSHA}
			}
			if !slices.Equal(h.run.planCalls, want) {
				t.Errorf("plans asked = %v, want %v", h.run.planCalls, want)
			}
		})
	}
}

func TestAnsibleReason_NarrowedToTheMachine(t *testing.T) {
	const why = "changes ansible/pfsense.yml"
	for _, tc := range []struct {
		name, machine, out, want, flag string
		applied                        string
	}{
		{name: "nothing for it", machine: "lap1", out: "fleet-ansible-plan: none lap1 nothing it runs there changes\n", flag: "0"},
		{name: "the hub", machine: "hub", out: "fleet-ansible-plan: none hub already patched to epoch 1\n", flag: "1"},
		{name: "something for it", machine: "lap1", out: "fleet-ansible-plan: run lap1 its fan changes\n", want: "its fan changes", flag: "0"},
		{name: "about another machine", machine: "lap1", out: "fleet-ansible-plan: none lap2 x\n", want: why, flag: "0"},
		{name: "no verdict", machine: "lap1", out: "noise\n", want: why, flag: "0"},
		{name: "a failure", machine: "lap1", want: why, flag: "0"},
		{name: "not a full sha", machine: "lap1", applied: "HEAD", want: why},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarnessWith(t, t.TempDir(), map[string]string{}, func(_ *harness, o *Options) { o.Dotfiles = "/src/dotfiles" })
			if tc.out != "" {
				h.run.ansiblePlanOut = map[string]string{tc.machine: tc.out}
			}
			applied := tc.applied
			if applied == "" {
				applied = oldSHA
			}
			cmp := Comparison{Status: "ahead", Files: []string{"docs/x.md", "ansible/pfsense.yml"}}
			if got := h.coord.ansibleReason(context.Background(), tc.machine, applied, targetSHA, cmp, nil); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			var want []string
			if tc.flag != "" {
				want = []string{"hub " + oldSHA + " " + targetSHA + " " + tc.machine + " /src/dotfiles " + tc.flag}
			}
			if !slices.Equal(h.run.ansiblePlanCalls, want) {
				t.Errorf("plans asked = %v, want %v", h.run.ansiblePlanCalls, want)
			}
		})
	}
}

// The rollout that asked for this (dotfiles 736c8e5..bf4e25a): docs, a
// gateway playbook and another host's script drained every machine. A
// machine none of it reaches applies with its agents running and without
// fleet-ansible; the one that gets the script drains for it.
func TestPlans_OnlyTheMachineItReachesDrains(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": targetSHA})
	mixedRange(h.gh)
	pins := []string{"file .config/mise/config.toml", "script 20-mise-install.sh"}
	h.run.planOut = map[string]string{"lap1": planned(pins...), "lap2": planned(append(pins, "script 42-get-out-server.sh")...)}
	h.run.ansiblePlanOut = map[string]string{
		"lap1": "fleet-ansible-plan: none lap1 nothing it runs there changes\n",
		"lap2": "fleet-ansible-plan: none lap2 nothing it runs there changes\n",
	}
	h.sched.live["lap1"] = liveCount{agents: 2, ok: true}
	h.sched.live["lap2"] = liveCount{agents: 1, ok: true}
	h.coord.poll(context.Background())

	if want := []string{"apply lap1 " + targetSHA}; !slices.Equal(h.run.calls, want) {
		t.Errorf("calls = %v, want %v", h.run.calls, want)
	}
	if want := []string{"lap1 " + undrainedEnv + "=1"}; !slices.Equal(h.run.envCalls, want) {
		t.Errorf("env = %v, want %v", h.run.envCalls, want)
	}
	ms := stateOf(t, h.coord.Snapshot(), "lap2")
	if ms.State != StateDraining || ms.NoDrain || ms.DrainWhy != "changes 42-get-out-server.sh" {
		t.Errorf("lap2 = %s no-drain %v why %q", ms.State, ms.NoDrain, ms.DrainWhy)
	}
}

// The real script hands the target's planner both commits' ansible/, and
// cleans up; without a planner, or with a commit it can't export, it gives
// no verdict.
func TestAnsiblePlanBootstrap(t *testing.T) {
	if testing.Short() {
		t.Skip("runs git and bash")
	}
	const planner = "#!/bin/bash\nd=$(dirname \"$0\")\necho \"fleet-ansible-plan: run $1 $(cat \"$2/v\")-$(cat \"$d/v\")${3:-}\"\n"
	origin, applied := newDotfilesRepo(t, map[string]string{"ansible/v": "old"})
	commit := func(path, body string) string {
		if err := os.WriteFile(filepath.Join(origin, path), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		gitRun(t, origin, "add", "-A")
		gitRun(t, origin, "commit", "-m", path)
		return gitRun(t, origin, "rev-parse", "HEAD")
	}
	noPlanner := commit("ansible/v", "new")
	target := commit("ansible/fleet-ansible-plan", planner)
	for _, tc := range []struct {
		name, applied, target, hub, want string
		fails                            bool
	}{
		{"a worker", applied, target, "0", "fleet-ansible-plan: run lap1 old-new", false},
		{"the hub", applied, target, "1", "fleet-ansible-plan: run lap1 old-new--local", false},
		{"no planner at the target", applied, noPlanner, "0", "", true},
		{"an applied commit it lacks", strings.Repeat("f", 40), target, "0", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			cmd := exec.Command("bash", "-c", ansiblePlanBootstrap, "fleet-ansible-plan",
				tc.applied, tc.target, "lap1", newClone(t, origin), tc.hub)
			cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "HOME="+t.TempDir())
			out, err := cmd.Output()
			if got := strings.TrimSpace(string(out)); got != tc.want || (err != nil) != tc.fails {
				t.Errorf("got %q, err %v; want %q, failing %v", got, err, tc.want, tc.fails)
			}
			assertTmpClean(t, tmp)
		})
	}
}
