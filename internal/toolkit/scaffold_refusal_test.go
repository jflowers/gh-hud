package toolkit

import (
	"context"
	"strings"
	"testing"
)

// Scaffold must refuse before any write when its own texts name the
// tool in a guarded org, and a scaffold whose texts are clean still
// opens its PR there.
func TestScaffoldRefusesToolNameInGuardedOrg(t *testing.T) {
	// A tool named for gh-hud puts the name in the PR's title, the
	// commit message and the PR body.
	guarded := strings.Replace(testManifest, `repo = "acme/app"`, `repo = "unbound-force/app"`, 1)
	guarded = strings.Replace(guarded, `tools = ["gaze", "uf"]`, `tools = ["gaze", "uf", "gh-hud"]`, 1)
	guarded += "\n[[tool]]\nname = \"gh-hud\"\nrelease = \"unbound-force/gh-hud\"\nmise = \"go:example.com/gh-hud\"\nbin = \"gh-hud\"\n"
	m := mustParse(t, guarded)
	uf, _ := m.Tool("uf")
	gaze, _ := m.Tool("gaze")
	hud, _ := m.Tool("gh-hud")
	f := &fakeRunner{t: t, answers: guardedAnswers()}
	s := &Scaffolder{Manifest: m, Run: f, GHWSRoot: "/ghws", WorkDir: t.TempDir(),
		Checkout: func(repo string) string { return "/ghws/" + repo }}
	runs := []Run{{Tool: uf, Version: "0.22.0", Path: "/bin/uf"}, {Tool: gaze, Version: "2.4.0", Path: "/bin/gaze"},
		{Tool: hud, Version: "1.0", Path: "/bin/gh-hud"}}
	res := s.Scaffold(context.Background(), m.Targets[0], runs, Options{})
	if res.Status != StatusFailed || !strings.Contains(res.Detail, "names this tool") {
		t.Fatalf("res %+v, want the name refusal", res)
	}
	for _, prefix := range []string{"git switch -q -c", "git commit", "git push", "gh pr create"} {
		if calls := f.ran(prefix); len(calls) != 0 {
			t.Errorf("%s ran anyway: %v", prefix, calls)
		}
	}

	// The same guarded repo, texts without the name: the PR still opens.
	f = &fakeRunner{t: t, answers: guardedAnswers()}
	s.Run = f
	res = s.Scaffold(context.Background(), m.Targets[0], runs[:2], Options{})
	if res.Status != StatusOpened {
		t.Fatalf("clean scaffold: %+v, calls %v", res, f.calls)
	}
	if len(f.ran("gh pr create")) != 1 {
		t.Error("no PR opened")
	}
}

// guardedAnswers is prAnswers for the guarded target repo.
func guardedAnswers() map[string]string {
	a := prAnswers()
	delete(a, "gh pr list --repo acme/app --state all --limit")
	a["gh pr list --repo unbound-force/app --state all --limit"] = "[]"
	return a
}
