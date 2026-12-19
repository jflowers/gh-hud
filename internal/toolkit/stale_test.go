package toolkit

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
)

// staleRuns is uf with force narrowed to its agent definitions, as the
// fleet's manifest sets it, and a target that accepts one customized
// agent.
func staleRuns(t *testing.T, f *fakeRunner) (*Scaffolder, Target, []Run) {
	t.Helper()
	s, runs := newScaffolder(t, f)
	runs[0].Tool.Force = []string{"--force"}
	runs[0].Tool.StalePaths = []string{".opencode/agents/"}
	tg := s.Manifest.Targets[0]
	tg.AcceptStale = []string{".opencode/agents/divisor-curator.md"}
	return s, tg, runs
}

// uf --force rewrites files a repo customizes on purpose (the review
// matrix, -custom packs) as well as agent definitions that lag the
// release. With stale_paths only the latter count, accept_stale keeps a
// deliberate customization out, and nothing force wrote stays.
func TestDriftStalePaths(t *testing.T) {
	a := prAnswers()
	a["git diff --cached --numstat"] = ""
	a["git diff --name-only"] = ".uf/review-matrix.yaml\n.opencode/agents/divisor-curator.md\n.opencode/agents/divisor-guard.md\n"
	a["git ls-files --others"] = ".opencode/agents/divisor-new.md\n.uf/packs/go-custom.md\n"
	f := &fakeRunner{t: t, answers: a}
	s, tg, runs := staleRuns(t, f)
	d := s.Drift(context.Background(), tg, runs)
	if d.Status != DriftFound || len(d.Files) != 0 ||
		!slices.Equal(d.Stale, []string{".opencode/agents/divisor-guard.md", ".opencode/agents/divisor-new.md"}) ||
		!slices.Equal(d.Accepted, []string{".opencode/agents/divisor-curator.md"}) {
		t.Fatalf("drift %+v", d)
	}
	if !d.Drifted() || !d.Fixable() {
		t.Errorf("stale-only drift isn't drifted/fixable: %+v", d)
	}
	if !strings.Contains(d.Summary(), "2 user-owned file(s)") {
		t.Errorf("summary %q", d.Summary())
	}
	if uf := f.ran("/bin/uf init"); len(uf) != 2 || uf[1].line != "/bin/uf init --force" {
		t.Errorf("uf ran %+v", uf)
	}
	if g := f.ran("/bin/gaze init"); len(g) != 1 {
		t.Errorf("gaze, without force, ran %d times", len(g))
	}
	if got := f.ran("git checkout -q --"); len(got) != 1 ||
		got[0].line != "git checkout -q -- .uf/review-matrix.yaml .opencode/agents/divisor-curator.md .opencode/agents/divisor-guard.md" {
		t.Errorf("reverted %+v", got)
	}
	if got := f.ran("git clean -fq --"); len(got) != 1 ||
		got[0].line != "git clean -fq -- .opencode/agents/divisor-new.md .uf/packs/go-custom.md" {
		t.Errorf("cleaned %+v", got)
	}
}

// Only the accepted customization differs: the repo matches the pin.
func TestDriftStaleAllAccepted(t *testing.T) {
	a := prAnswers()
	a["git diff --cached --numstat"] = ""
	a["git diff --name-only"] = ".uf/review-matrix.yaml\n.opencode/agents/divisor-curator.md\n"
	s, tg, runs := staleRuns(t, &fakeRunner{t: t, answers: a})
	d := s.Drift(context.Background(), tg, runs)
	if d.Status != DriftNone || d.Drifted() || len(d.Stale) != 0 ||
		!slices.Equal(d.Accepted, []string{".opencode/agents/divisor-curator.md"}) {
		t.Fatalf("drift %+v", d)
	}
}

// The fix refreshes stale files: they keep what force wrote, while the
// rest it wrote and accepted customizations go back, and the PR is held.
func TestScaffoldRefreshStale(t *testing.T) {
	a := prAnswers()
	a["git diff --cached --numstat"] = "4\t2\t.opencode/agents/divisor-guard.md\n"
	a["git diff --name-only"] = ".uf/review-matrix.yaml\n.opencode/agents/divisor-curator.md\n.opencode/agents/divisor-guard.md\n"
	f := &fakeRunner{t: t, answers: a, fails: map[string]bool{"gh api repos/acme/app/labels/hold": true}}
	s, tg, runs := staleRuns(t, f)
	s.Manifest.HoldPaths = nil
	res := s.Scaffold(context.Background(), tg, runs, Options{RefreshStale: true})
	if res.Status != StatusOpened || !res.Held || !slices.Equal(res.Refreshed, []string{".opencode/agents/divisor-guard.md"}) ||
		!slices.Equal(res.StaleChecked, []string{"uf"}) {
		t.Fatalf("result %+v", res)
	}
	if got := f.ran("git checkout -q --"); len(got) != 1 ||
		got[0].line != "git checkout -q -- .uf/review-matrix.yaml .opencode/agents/divisor-curator.md" {
		t.Errorf("reverted %+v", got)
	}
	pr := f.ran("gh pr create")
	if len(pr) != 1 || !strings.Contains(pr[0].line, "--label hold") || !strings.Contains(pr[0].line, "1 user-owned file(s) refreshed") {
		t.Errorf("pr create %+v", pr)
	}

	// A rollout's scaffold doesn't refresh: no forced run.
	f2 := &fakeRunner{t: t, answers: a}
	s2, tg2, runs2 := staleRuns(t, f2)
	s2.Scaffold(context.Background(), tg2, runs2, Options{DryRun: true})
	if got := f2.ran("/bin/uf init --force"); len(got) != 0 {
		t.Errorf("a plain scaffold forced: %+v", got)
	}
}

// A tool that sets force counts as verified only once its forced pass ran.
func TestVerifiable(t *testing.T) {
	runs := []Run{{Tool: Tool{Name: "uf", Force: []string{"--force"}}}, {Tool: Tool{Name: "dewey"}}}
	if got := verifiable(runs, nil); len(got) != 1 || got[0].Tool.Name != "dewey" {
		t.Errorf("unchecked: %+v", got)
	}
	if got := verifiable(runs, []string{"uf"}); len(got) != 2 {
		t.Errorf("checked: %+v", got)
	}
}

func TestUnderAny(t *testing.T) {
	for path, want := range map[string]bool{
		".opencode/agents/a.md":    true,
		".opencode/agents":         true,
		".opencode/agentsx/a.md":   false,
		".opencode/commands/a.md":  false,
		".uf/review-matrix.yaml":   true,
		".uf/review-matrix.yaml.x": false,
	} {
		if got := underAny(path, []string{".opencode/agents/", ".uf/review-matrix.yaml", ""}); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
}

func TestManifestStalePaths(t *testing.T) {
	m := strings.Replace(testManifest, `bin = "unbound-force"`, "bin = \"unbound-force\"\nstale_paths = [\".opencode/agents/\"]", 1)
	if _, err := Parse([]byte(m)); err == nil || !strings.Contains(err.Error(), "no force") {
		t.Errorf("stale_paths without force: %v", err)
	}
	m = strings.Replace(m, "stale_paths", "force = [\"--force\"]\nstale_paths", 1)
	m = strings.Replace(m, `tools = ["gaze", "uf"]`, "tools = [\"gaze\", \"uf\"]\naccept_stale = [\".opencode/agents/divisor-curator.md\"]", 1)
	got := mustParse(t, m)
	uf, _ := got.Tool("uf")
	if !slices.Equal(uf.StalePaths, []string{".opencode/agents/"}) ||
		!slices.Equal(got.Targets[0].AcceptStale, []string{".opencode/agents/divisor-curator.md"}) {
		t.Errorf("parsed %+v / %+v", uf, got.Targets[0])
	}
}

// staleCoord is driftCoord with uf's agent definitions checked.
func staleCoord(t *testing.T) *coordFixture {
	t.Helper()
	fx := driftCoord(t)
	data, err := os.ReadFile(fx.c.opts.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	m := strings.Replace(string(data), `bin = "unbound-force"`,
		"bin = \"unbound-force\"\nforce = [\"--force\"]\nstale_paths = [\".opencode/agents/\"]", 1)
	if err := os.WriteFile(fx.c.opts.ManifestPath, []byte(m), 0o600); err != nil {
		t.Fatal(err)
	}
	return fx
}

// A repo whose only difference is a stale agent definition is announced
// as drift and its fix refreshes it. (jflowers/get-out read as matching
// uf 0.26.0 with an April divisor-curator.md: uf had no forced pass, so
// the check never looked at the agents the init skips.)
func TestCoordinatorStaleOnlyDrift(t *testing.T) {
	fx := staleCoord(t)
	fx.f.answers["git diff --cached --numstat"] = ""
	fx.c.checkDrift(context.Background())
	if d := fx.c.Snapshot().Drift[0]; d.Status != DriftNone {
		t.Fatalf("drift %+v", d)
	}
	m, err := Load(fx.c.opts.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if v := fx.c.scaffolder(m).Verified; v["acme/app"]["uf"] != "0.22.0" {
		t.Errorf("a clean forced pass didn't verify: %v", v)
	}

	fx.f.answers["git diff --name-only"] = ".opencode/agents/divisor-curator.md\n"
	fx.c.checkDrift(context.Background())
	d := fx.c.Snapshot().Drift[0]
	if !d.Drifted() || !d.Fixable() || !slices.Equal(d.Stale, []string{".opencode/agents/divisor-curator.md"}) {
		t.Fatalf("drift %+v", d)
	}
	if len(fx.notes) != 1 || !strings.Contains(fx.notes[0], "acme/app no longer match the pins") {
		t.Errorf("notes %v", fx.notes)
	}
	before := len(fx.f.ran("/bin/uf init --force"))
	// The refreshed agent is what the fix's scaffold stages.
	fx.f.answers["git diff --cached --numstat"] = "3\t1\t.opencode/agents/divisor-curator.md\n"
	if err := fx.c.FixDrift("acme/app"); err != nil {
		t.Fatal(err)
	}
	waitFixed(t, fx.c)
	if d := fx.c.Snapshot().Drift[0]; d.FixErr != "" || d.Fix == "" {
		t.Fatalf("fix %+v", d)
	}
	if got := len(fx.f.ran("/bin/uf init --force")); got != before+1 {
		t.Errorf("the fix didn't refresh with force: %d forced runs, %d before", got, before)
	}
}

// A drift pass that found stale files doesn't note the target verified,
// and one whose tool sets force but whose forced pass didn't run (a fix
// that changed nothing, from before RefreshStale) verifies only the rest.
func TestCoordinatorStaleNotVerified(t *testing.T) {
	fx := staleCoord(t)
	fx.f.answers["git diff --cached --numstat"] = ""
	fx.f.answers["git diff --name-only"] = ".opencode/agents/divisor-curator.md\n"
	fx.c.checkDrift(context.Background())
	m, err := Load(fx.c.opts.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if v := fx.c.scaffolder(m).Verified; v["acme/app"] != nil {
		t.Errorf("stale drift verified: %v", v)
	}
	fx.c.mu.Lock()
	uf, _ := m.Tool("uf")
	fx.c.noteVerifiedLocked("acme/app", verifiable([]Run{{Tool: uf, Version: "0.22.0"}}, nil))
	fx.c.mu.Unlock()
	if v := fx.c.scaffolder(m).Verified; v["acme/app"] != nil {
		t.Errorf("unchecked force tool verified: %v", v)
	}
}

// A fix whose scaffold changes nothing clears the stale list.
func TestCoordinatorFixCurrentClearsStale(t *testing.T) {
	fx := driftCoord(t)
	fx.c.mu.Lock()
	fx.c.drift = []Drift{{Target: "acme/app", Status: DriftFound, Stale: []string{".opencode/agents/x.md"}}}
	fx.c.mu.Unlock()
	fx.f.answers["git diff --cached --numstat"] = ""
	if err := fx.c.FixDrift("acme/app"); err != nil {
		t.Fatal(err)
	}
	waitFixed(t, fx.c)
	if d := fx.c.Snapshot().Drift[0]; d.Status != DriftNone || len(d.Stale) != 0 {
		t.Fatalf("drift %+v", d)
	}
}
