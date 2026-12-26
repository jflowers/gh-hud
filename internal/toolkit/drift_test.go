package toolkit

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A scaffold at the pins that changes tool-owned files is drift; when
// the repo was last scaffolded below the pin, it missed a rollout.
func TestDriftFound(t *testing.T) {
	a := prAnswers()
	a["git log -n 500"] = "uf 0.21.0\n"
	f := &fakeRunner{t: t, answers: a}
	s, runs := newScaffolder(t, f)
	d := s.Drift(context.Background(), s.Manifest.Targets[0], runs)
	if d.Status != DriftFound || !d.Drifted() || !d.Held || d.Added != 10 || d.Deleted != 2 ||
		!slices.Equal(d.Files, []string{".opencode/commands/uf.finale.md"}) || !slices.Equal(d.Behind, []string{"uf 0.21.0 < 0.22.0"}) {
		t.Fatalf("drift %+v", d)
	}
	if !strings.Contains(d.Summary(), "missed a rollout: uf 0.21.0 < 0.22.0") || !strings.Contains(d.Summary(), "1 tool-owned file(s) differ") {
		t.Errorf("summary %q", d.Summary())
	}
	wt := filepath.Join(s.WorkDir, "drift-acme_app")
	if uf := f.ran("/bin/uf init"); len(uf) != 1 || uf[0].dir != wt {
		t.Errorf("uf ran %+v", uf)
	}
	for _, write := range []string{"git commit", "git push", "gh pr create", "git switch"} {
		if got := f.ran(write); len(got) > 0 {
			t.Errorf("a drift check ran %s", got[0].line)
		}
	}
	if got := f.ran("git worktree remove --force " + wt); len(got) < 2 {
		t.Error("the scratch worktree stayed")
	}
}

func TestDriftNone(t *testing.T) {
	a := prAnswers()
	a["git diff --cached --numstat"] = ""
	s, runs := newScaffolder(t, &fakeRunner{t: t, answers: a})
	if d := s.Drift(context.Background(), s.Manifest.Targets[0], runs); d.Status != DriftNone || d.Drifted() {
		t.Fatalf("drift %+v", d)
	}
}

// Scaffolded from a newer release than the pin isn't drift, and nothing
// runs.
func TestDriftAhead(t *testing.T) {
	a := prAnswers()
	a["git log -n 500"] = "uf 0.23.0\n"
	f := &fakeRunner{t: t, answers: a}
	s, runs := newScaffolder(t, f)
	d := s.Drift(context.Background(), s.Manifest.Targets[0], runs)
	if d.Status != DriftAhead || d.Drifted() || !strings.Contains(d.Detail, "uf at 0.23.0, pin 0.22.0") {
		t.Fatalf("drift %+v", d)
	}
	if len(f.ran("/bin/")) > 0 {
		t.Error("an init ran")
	}
}

// With force, the user-owned files the init skips but that differ from
// the release are listed apart.
func TestDriftStaleUserOwned(t *testing.T) {
	a := prAnswers()
	a["git diff --cached --numstat"] = "3\t1\t.uf/schemas/a.json\n"
	a["git diff --name-only"] = ".gaze/config.yaml\n"
	f := &fakeRunner{t: t, answers: a}
	s, runs := newScaffolder(t, f)
	runs[1].Tool.Force = []string{"--force"} // gaze
	d := s.Drift(context.Background(), s.Manifest.Targets[0], runs)
	if d.Status != DriftFound || d.Held || !slices.Equal(d.Files, []string{".uf/schemas/a.json"}) || !slices.Equal(d.Stale, []string{".gaze/config.yaml"}) {
		t.Fatalf("drift %+v", d)
	}
	// Stale alone is drift: the fix refreshes it.
	if !d.Drifted() || !slices.Equal(d.staleChecked, []string{"gaze"}) {
		t.Errorf("drifted %v, checked %v", d.Drifted(), d.staleChecked)
	}
	// What force wrote doesn't stay in the scratch tree.
	if got := f.ran("git checkout -q -- .gaze/config.yaml"); len(got) != 1 {
		t.Errorf("not reverted: %+v", f.ran("git checkout"))
	}
	if g := f.ran("/bin/gaze init"); len(g) != 2 || g[1].line != "/bin/gaze init --ci --gaze-version v2.4.0 --force" {
		t.Errorf("gaze ran %+v", g)
	}
	if uf := f.ran("/bin/uf init"); len(uf) != 1 {
		t.Errorf("uf, without force, ran %d times", len(uf))
	}
}

func driftCoord(t *testing.T) *coordFixture {
	t.Helper()
	fx := newCoord(t)
	dir := fx.c.opts.StateDir
	mise := filepath.Join(dir, "mise.toml")
	if err := os.WriteFile(mise, []byte("[tools]\n\"go:example.com/uf\" = \"0.22.0\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(fx.c.opts.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fx.c.opts.ManifestPath, append([]byte("mise_config = \""+mise+"\"\n"), data...), 0o600); err != nil {
		t.Fatal(err)
	}
	return fx
}

// A pass keeps every target's drift in toolkit.json; only a target that
// newly drifts after the first pass is announced; a fix opens the scaffold
// PR at the pins.
func TestCoordinatorDrift(t *testing.T) {
	fx := driftCoord(t)
	fx.c.checkDrift(context.Background())
	snap := fx.c.Snapshot()
	if len(snap.Drift) != 1 || snap.Drift[0].Target != "acme/app" || !snap.Drift[0].Drifted() || snap.DriftAt.IsZero() {
		t.Fatalf("drift %+v", snap.Drift)
	}
	if len(fx.notes) != 0 {
		t.Errorf("the first pass announced %v", fx.notes)
	}
	if got := fx.f.ran("mise install go:example.com/uf@0.22.0"); len(got) == 0 {
		t.Error("didn't install the pinned uf")
	}

	again, err := NewCoordinator(fx.c.opts)
	if err != nil {
		t.Fatal(err)
	}
	if s := again.Snapshot(); len(s.Drift) != 1 || !s.DriftAt.Equal(snap.DriftAt) {
		t.Errorf("not kept: %+v", s.Drift)
	}

	if err := fx.c.FixDrift("acme/other"); err == nil {
		t.Error("fixed an unknown target")
	}
	if err := fx.c.FixDrift("acme/app"); err != nil {
		t.Fatal(err)
	}
	if err := fx.c.FixDrift("acme/app"); err == nil {
		t.Error("fixed twice at once")
	}
	waitFixed(t, fx.c)
	d := fx.c.Snapshot().Drift[0]
	if d.Fixing || d.Fix != "https://github.com/acme/app/pull/7" || d.FixErr != "" {
		t.Fatalf("after the fix: %+v", d)
	}
	if pr := fx.f.ran("gh pr create --repo acme/app"); len(pr) != 1 || !strings.Contains(pr[0].line, "re-scaffold with uf 0.22.0") {
		t.Errorf("fix PR: %+v", pr)
	}
	if err := fx.c.FixDrift("acme/app"); err == nil || !strings.Contains(err.Error(), "already has a fix") {
		t.Errorf("a second fix: %v", err)
	}

	// The next pass keeps the fix while the drift lasts and its PR is open.
	fx.f.answers["gh pr view https://github.com/acme/app/pull/7"] = `{"state":"OPEN"}`
	fx.c.checkDrift(context.Background())
	if d := fx.c.Snapshot().Drift[0]; d.Fix != "https://github.com/acme/app/pull/7" {
		t.Errorf("the fix went: %+v", d)
	}
}

// A fix PR that was closed or merged while the target still drifts stops
// blocking a new fix; one gh can't answer for still blocks it.
func TestCoordinatorDriftFixPRDone(t *testing.T) {
	const pr = "https://github.com/acme/app/pull/7"
	for _, tc := range []struct {
		name, answer string
		fails        bool
		want         string
	}{
		{name: "closed", answer: `{"state":"CLOSED"}`},
		{name: "merged", answer: `{"state":"MERGED"}`},
		{name: "gh fails", fails: true, want: pr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := driftCoord(t)
			// A fix announces itself once it's done: wait on that, not a poll.
			done := make(chan string, 2)
			fx.c.opts.Notify = func(_, body string) { done <- body }
			fx.c.checkDrift(context.Background())
			if err := fx.c.FixDrift("acme/app"); err != nil {
				t.Fatal(err)
			}
			if got, want := <-done, "acme/app: PR opened "+pr; got != want {
				t.Fatalf("first fix: %q, want %q", got, want)
			}
			if d := fx.c.Snapshot().Drift[0]; d.Fix != pr {
				t.Fatalf("after the fix: %+v", d)
			}
			fx.f.answers["gh pr view "+pr] = tc.answer
			if tc.fails {
				fx.f.fails = map[string]bool{"gh pr view " + pr: true}
			}
			fx.c.checkDrift(context.Background())
			d := fx.c.Snapshot().Drift[0]
			if !d.Drifted() || d.Fix != tc.want {
				t.Fatalf("after the pass: %+v, want fix %q", d, tc.want)
			}
			err := fx.c.FixDrift("acme/app")
			if tc.want != "" {
				if want := "can't fix: acme/app already has a fix: " + pr; err == nil || err.Error() != want {
					t.Fatalf("FixDrift = %v, want %q", err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("FixDrift = %v", err)
			}
			if got, want := <-done, "acme/app: PR opened "+pr; got != want {
				t.Errorf("second fix: %q, want %q", got, want)
			}
			if got := fx.f.ran("gh pr create --repo acme/app"); len(got) != 2 {
				t.Errorf("fix PRs opened: %d, want 2", len(got))
			}
		})
	}
}

func TestCoordinatorDriftAnnouncesNew(t *testing.T) {
	fx := driftCoord(t)
	fx.f.answers["git diff --cached --numstat"] = ""
	fx.c.checkDrift(context.Background())
	if d := fx.c.Snapshot().Drift[0]; d.Status != DriftNone {
		t.Fatalf("drift %+v", d)
	}
	fx.f.answers["git diff --cached --numstat"] = "1\t1\t.uf/x\n"
	fx.c.checkDrift(context.Background())
	if len(fx.notes) != 1 || !strings.Contains(fx.notes[0], "acme/app no longer match the pins") {
		t.Errorf("notes %v", fx.notes)
	}
	if err := fx.c.FixDrift("acme/app"); err != nil {
		t.Fatal(err)
	}
	waitFixed(t, fx.c)
}

// waitFixed waits for the fixes FixDrift started.
func waitFixed(t *testing.T, c *Coordinator) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for slices.ContainsFunc(c.Snapshot().Drift, func(d Drift) bool { return d.Fixing }) {
		if time.Now().After(deadline) {
			t.Fatal("the fix didn't finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A target whose tool is rolling out isn't checked: its scaffold PR is
// the fix.
func TestCoordinatorDriftSkipsRollingOut(t *testing.T) {
	fx := driftCoord(t)
	fx.c.rollouts = []Rollout{{ID: "uf@0.22.0", Tool: "uf", Version: "0.22.0", Stage: StageTrack}}
	fx.c.checkDrift(context.Background())
	if d := fx.c.Snapshot().Drift[0]; d.Status != DriftRolling {
		t.Fatalf("drift %+v", d)
	}
	if len(fx.f.ran("/bin/uf init")) > 0 {
		t.Error("an init ran mid-rollout")
	}
	if err := fx.c.FixDrift("acme/app"); err == nil {
		t.Error("fixed a target mid-rollout")
	}
}

// A pass that can't run keeps the last one and says why.
func TestCoordinatorDriftFails(t *testing.T) {
	fx := driftCoord(t)
	fx.c.checkDrift(context.Background())
	fx.f.fails = map[string]bool{"mise install": true}
	fx.c.checkDrift(context.Background())
	s := fx.c.Snapshot()
	if len(s.Drift) != 1 || !strings.Contains(s.DriftErr, "mise install") {
		t.Fatalf("drift %+v err %q", s.Drift, s.DriftErr)
	}
}

// A repo whose records say it's behind the pin, but that a scaffold at
// the pin leaves alone, missed nothing: an up-to-date rollout leaves no
// record.
func TestDriftBehindButUnchanged(t *testing.T) {
	a := prAnswers()
	a["git log -n 500"] = "uf 0.21.0\n"
	a["git diff --cached --numstat"] = ""
	s, runs := newScaffolder(t, &fakeRunner{t: t, answers: a})
	if d := s.Drift(context.Background(), s.Manifest.Targets[0], runs); d.Status != DriftNone || len(d.Behind) > 0 {
		t.Fatalf("drift %+v", d)
	}
}

// What a scaffold found a target already held counts as its version.
func TestRecordedIncludesVerified(t *testing.T) {
	a := prAnswers()
	a["git log -n 500"] = "uf 0.21.0\ngaze 2.4.0\n"
	s, _ := newScaffolder(t, &fakeRunner{t: t, answers: a})
	s.Verified = map[string]map[string]string{"acme/app": {"uf": "0.22.0", "gaze": "2.3.0"}, "acme/other": {"uf": "9.0.0"}}
	got, err := s.Recorded(context.Background(), s.Manifest.Targets[0])
	if err != nil {
		t.Fatal(err)
	}
	if got["uf"] != "0.22.0" || got["gaze"] != "2.4.0" {
		t.Errorf("recorded %v", got)
	}
}

// Inits run with the environment mise gives the fleet's tools now, not
// the one this process started with.
func TestInitsRunWithMiseEnv(t *testing.T) {
	dir := t.TempDir()
	mise := filepath.Join(dir, "mise.toml")
	if err := os.WriteFile(mise, []byte("[tools]\n\"go:example.com/uf\" = \"0.22.0\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := prAnswers()
	a["mise which"] = "/bin/uf\n"
	a["mise env --json"] = `{"PATH":"/mise/node/24/bin:/usr/bin","GOROOT":"/mise/go"}`
	f := &fakeRunner{t: t, answers: a}
	s, _ := newScaffolder(t, f)
	s.Manifest.MiseConfig = mise
	runs, err := s.Resolve(context.Background(), map[string]string{"uf": ""})
	if err != nil {
		t.Fatal(err)
	}
	if env := f.ran("mise env --json"); len(env) != 1 || env[0].dir != s.WorkDir {
		t.Errorf("mise env ran %+v", env)
	}
	want := []string{"PATH=/mise/node/24/bin:/usr/bin", "GOROOT=/mise/go"}
	if !slices.Equal(s.Env, want) {
		t.Fatalf("env %q", s.Env)
	}
	s.Scaffold(context.Background(), s.Manifest.Targets[0], For(s.Manifest.Targets[0], runs), Options{DryRun: true})
	if len(f.envs) != 1 || !slices.Equal(f.envs[0], want) {
		t.Errorf("the init ran with %q", f.envs)
	}
	if git := f.ran("git add"); len(git) == 0 {
		t.Error("no scaffold")
	}
}

func TestResolveFailsWithoutMiseEnv(t *testing.T) {
	dir := t.TempDir()
	mise := filepath.Join(dir, "mise.toml")
	if err := os.WriteFile(mise, []byte("[tools]\n\"go:example.com/uf\" = \"0.22.0\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := prAnswers()
	a["mise which"] = "/bin/uf\n"
	s, _ := newScaffolder(t, &fakeRunner{t: t, answers: a, fails: map[string]bool{"mise env": true}})
	s.Manifest.MiseConfig = mise
	if _, err := s.Resolve(context.Background(), map[string]string{"uf": ""}); err == nil || !strings.Contains(err.Error(), "mise env") {
		t.Errorf("err %v", err)
	}
}

func TestMatchTarget(t *testing.T) {
	labels := []string{"acme/app", "fullsend-ai/agents (overlay)", "x/y (overlay)", "x/y (mirror)"}
	for name, want := range map[string]string{
		"acme/app":                     "acme/app",
		"fullsend-ai/agents (overlay)": "fullsend-ai/agents (overlay)",
		"fullsend-ai/agents":           "fullsend-ai/agents (overlay)",
		"FullSend-AI/Agents":           "fullsend-ai/agents (overlay)",
		"nope":                         "",
	} {
		if got, err := MatchTarget(labels, name); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", name, got, err, want)
		}
	}
	if _, err := MatchTarget(labels, "x/y"); err == nil {
		t.Error("an ambiguous name matched")
	}
	if got := ShortName(labels, "fullsend-ai/agents (overlay)"); got != "fullsend-ai/agents" {
		t.Errorf("short %q", got)
	}
	if got := ShortName(labels, "x/y (overlay)"); got != "x/y (overlay)" {
		t.Errorf("ambiguous short %q", got)
	}
	if got := ShortName([]string{"a/b", "a/b (overlay)"}, "a/b (overlay)"); got != "a/b (overlay)" {
		t.Errorf("shadowed short %q", got)
	}
}

// A clean pass, a rollout that found a target up to date, and a fix that
// changed nothing all count as the target's version from then on, and
// it's kept.
func TestCoordinatorRecordsVerified(t *testing.T) {
	fx := driftCoord(t)
	fx.c.rollouts = []Rollout{{ID: "gaze@2.4.0", Tool: "gaze", Version: "2.4.0", Stage: StageDone,
		Targets: []TargetRun{{Target: "acme/app", Status: StatusCurrent}, {Target: "acme/none", Status: StatusCurrent, Detail: "no tools to run"}}}}
	fx.f.answers["git diff --cached --numstat"] = ""
	fx.c.checkDrift(context.Background())
	if d := fx.c.Snapshot().Drift[0]; d.Status != DriftNone {
		t.Fatalf("drift %+v", d)
	}
	again, err := NewCoordinator(fx.c.opts)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Load(fx.c.opts.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	v := again.scaffolder(m).Verified
	if v["acme/app"]["uf"] != "0.22.0" || v["acme/app"]["gaze"] != "2.4.0" || v["acme/none"] != nil {
		t.Errorf("verified %v", v)
	}
}

// An overlay's drift row is fixed by its name without the note.
func TestCoordinatorFixByShortName(t *testing.T) {
	fx := driftCoord(t)
	fx.c.checkDrift(context.Background())
	fx.c.mu.Lock()
	fx.c.drift[0].Target = "acme/app (overlay)"
	fx.c.mu.Unlock()
	err := fx.c.FixDrift("acme/app")
	if err != nil {
		t.Fatal(err)
	}
	waitFixed(t, fx.c)
	// The manifest names it acme/app, so this fix fails, but it ran for
	// the right row.
	if d := fx.c.Snapshot().Drift[0]; d.FixErr == "" || !strings.Contains(d.FixErr, "acme/app (overlay)") {
		t.Errorf("fix %+v", d)
	}
}
