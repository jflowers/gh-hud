package toolkit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// uf 0.23.0's summary when review plugin activation fails: it still
// exits 0.
const ufPartialOutput = `
uf init: 91 files processed

Sub-tool initialization:
  ✓ .gitignore configured
  ✗ review-plugins failed (activation: inactive; install plugin dependencies: exit status 1)
                     Error: install plugin dependencies: exit status 1
  — AGENTS.md sibling section skipped (stealth)
  ✓ opencode.json configured
`

const ufProblems = `problems = ['^✗ ', '^— review-plugins skipped']`

func problemManifest(t *testing.T) *Manifest {
	t.Helper()
	return mustParse(t, strings.Replace(testManifest, `bin = "unbound-force"`, `bin = "unbound-force"`+"\n"+ufProblems, 1))
}

func TestProblemLines(t *testing.T) {
	m := problemManifest(t)
	uf, _ := m.Tool("uf")
	got := uf.ProblemLines(ufPartialOutput)
	want := []string{"✗ review-plugins failed (activation: inactive; install plugin dependencies: exit status 1)"}
	if !slices.Equal(got, want) {
		t.Errorf("lines %q", got)
	}
	if got := uf.ProblemLines("Sub-tool initialization:\n  — review-plugins skipped (opencode not found on PATH; npm dependencies installed)\n  — .gitignore skipped (stealth)\n"); len(got) != 1 || !strings.Contains(got[0], "opencode not found") {
		t.Errorf("skipped %q", got)
	}
	if got := uf.ProblemLines("  ✓ review-plugins activated (activation: active)\n"); got != nil {
		t.Errorf("clean run %q", got)
	}
	if gaze, _ := m.Tool("gaze"); gaze.ProblemLines(ufPartialOutput) != nil {
		t.Error("a tool without problems matched")
	}
}

func TestProblemsChecked(t *testing.T) {
	bad := strings.Replace(testManifest, `bin = "unbound-force"`, `bin = "unbound-force"`+"\nproblems = ['(']", 1)
	if _, err := Parse([]byte(bad)); err == nil || !strings.Contains(err.Error(), `problem "("`) {
		t.Errorf("bad pattern: %v", err)
	}
	noInit := testManifest + "\n[[tool]]\nname = \"plugin\"\nnpm = \"x\"\npin_file = \"a\"\npin = \"{version}\"\nproblems = ['x']\n"
	if _, err := Parse([]byte(noInit)); err == nil || !strings.Contains(err.Error(), "no init to run") {
		t.Errorf("problems without an init: %v", err)
	}
}

// An init that exits 0 but reports a problem fails the scaffold: no
// commit, push or PR, and the reason names the line and the kept output.
func TestScaffoldFailsOnReportedProblem(t *testing.T) {
	a := prAnswers()
	a["/bin/uf init"] = ufPartialOutput
	f := &fakeRunner{t: t, answers: a}
	s, runs := newScaffolder(t, f)
	s.Manifest = problemManifest(t)
	runs[0].Tool, _ = s.Manifest.Tool("uf")
	s.LogDir = filepath.Join(t.TempDir(), "logs")

	res := s.Scaffold(context.Background(), s.Manifest.Targets[0], For(s.Manifest.Targets[0], runs), Options{})
	if res.Status != StatusFailed || !strings.Contains(res.Detail, "uf 0.22.0: init exited 0 but reported: ✗ review-plugins failed") {
		t.Fatalf("result %+v", res)
	}
	for _, write := range []string{"git commit", "git push", "gh pr create"} {
		if got := f.ran(write); len(got) > 0 {
			t.Errorf("ran %s", got[0].line)
		}
	}
	_, path, ok := strings.Cut(res.Detail, "(output: ")
	if !ok {
		t.Fatalf("no output path in %q", res.Detail)
	}
	data, err := os.ReadFile(strings.TrimSuffix(path, ")"))
	if err != nil || !strings.Contains(string(data), "✗ review-plugins failed") || !strings.Contains(string(data), "target: acme/app") {
		t.Errorf("log %q %v", data, err)
	}

	d := s.Drift(context.Background(), s.Manifest.Targets[0], For(s.Manifest.Targets[0], runs))
	if d.Status != DriftFailed || !strings.Contains(d.Detail, "review-plugins failed") {
		t.Errorf("drift %+v", d)
	}
}

// A clean run's output is kept too, and an init that fails names its
// output.
func TestInitOutputKept(t *testing.T) {
	a := prAnswers()
	a["/bin/uf init"] = "  ✓ review-plugins activated (activation: active)\n"
	f := &fakeRunner{t: t, answers: a, fails: map[string]bool{"/bin/gaze init": true}}
	s, runs := newScaffolder(t, f)
	s.Manifest = problemManifest(t)
	s.LogDir = filepath.Join(t.TempDir(), "logs")
	target := s.Manifest.Targets[1] // the overlay: uf only
	if res := s.Scaffold(context.Background(), target, For(target, runs), Options{DryRun: true}); res.Status != StatusDryRun {
		t.Fatalf("clean run %+v", res)
	}
	logs, _ := os.ReadDir(s.LogDir)
	if len(logs) != 1 || !strings.Contains(logs[0].Name(), "acme_app__overlay_-uf-0.22.0") {
		t.Fatalf("logs %v", logs)
	}

	res := s.Scaffold(context.Background(), s.Manifest.Targets[0], For(s.Manifest.Targets[0], runs), Options{})
	if res.Status != StatusFailed || !strings.Contains(res.Detail, "gaze 2.4.0") || !strings.Contains(res.Detail, "(output: "+s.LogDir) {
		t.Errorf("failed init %+v", res)
	}
}

func TestLogsBounded(t *testing.T) {
	s, runs := newScaffolder(t, &fakeRunner{t: t})
	s.LogDir = t.TempDir()
	for i := range maxLogs + 5 {
		name := fmt.Sprintf("20260101T000000.%03d-x.log", i)
		if err := os.WriteFile(filepath.Join(s.LogDir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.saveLog(s.Manifest.Targets[0], runs[0], nil, "out", nil)
	logs, _ := os.ReadDir(s.LogDir)
	if len(logs) != maxLogs {
		t.Fatalf("%d logs", len(logs))
	}
	if logs[0].Name() == "20260101T000000.000-x.log" {
		t.Error("the oldest stayed")
	}
}

// A repo whose scaffold fails in a rollout is announced right away.
func TestRolloutAnnouncesFailedTarget(t *testing.T) {
	fx := newCoord(t)
	ctx := context.Background()
	id, err := fx.c.Start(ctx, "uf", "")
	if err != nil {
		t.Fatal(err)
	}
	fx.c.Step(ctx)
	fx.f.answers["gh pr view https://github.com/jflowers/dotfiles/pull/30"] = `{"state":"MERGED"}`
	fx.f.fails = map[string]bool{"/bin/uf init": true}
	fx.c.Step(ctx)
	r := fx.rollout(t, id)
	if len(r.Targets) != 1 || r.Targets[0].Status != StatusFailed {
		t.Fatalf("targets %+v", r.Targets)
	}
	if !slices.ContainsFunc(fx.notes, func(n string) bool {
		return strings.HasPrefix(n, "toolkit: uf@0.22.0: acme/app failed: uf 0.22.0: ")
	}) {
		t.Errorf("notes %v", fx.notes)
	}
}
