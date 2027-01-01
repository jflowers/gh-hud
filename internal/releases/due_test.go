package releases

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRepoDue_Rules(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	daysAgo := func(n int) time.Time { return now.Add(-time.Duration(n) * 24 * time.Hour) }
	base := Repo{Repo: "acme/tool", Latest: "v1.2.0", Ahead: 25, Rules: DefaultRules(),
		Pending: Pending{Feats: 2, Fixes: 1, Oldest: daysAgo(3)}}
	cases := []struct {
		name string
		edit func(r *Repo)
		due  bool
		why  string
	}{
		{"over max_ahead", func(*Repo) {}, true, "25 commits (over 20); 3 user-facing"},
		{"at max_ahead", func(r *Repo) { r.Ahead = 20 }, false, ""},
		{"over max_age", func(r *Repo) { r.Ahead = 3; r.Pending.Oldest = daysAgo(16) }, true, "oldest 16d (over 14d); 3 user-facing"},
		{"both", func(r *Repo) { r.Pending.Oldest = daysAgo(15) }, true, "25 commits (over 20), oldest 15d (over 14d); 3 user-facing"},
		{"young and few", func(r *Repo) { r.Ahead = 3 }, false, ""},
		{"chores only", func(r *Repo) { r.Pending = Pending{Oldest: daysAgo(30)} }, false, ""},
		{"min_changes unmet", func(r *Repo) { r.Rules.MinChanges = 4 }, false, ""},
		{"min_changes met", func(r *Repo) { r.Rules.MinChanges = 3 }, true, "25 commits (over 20); 3 user-facing"},
		{"a breaking change counts", func(r *Repo) { r.Pending = Pending{Breaking: 1} }, true, "25 commits (over 20); 1 user-facing"},
		{"off", func(r *Repo) { r.Rules.Off = true }, false, ""},
		{"no release yet", func(r *Repo) { r.Latest = "" }, false, ""},
		{"compare unread", func(r *Repo) { r.Ahead = -1 }, false, ""},
		{"max_age unset", func(r *Repo) { r.Ahead = 3; r.Rules.MaxAge = 0; r.Pending.Oldest = daysAgo(90) }, false, ""},
		{"oldest unknown", func(r *Repo) { r.Ahead = 3; r.Pending.Oldest = time.Time{} }, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := base
			c.edit(&r)
			due, why := Due(r, now)
			if due != c.due || why != c.why {
				t.Errorf("Due = %v %q, want %v %q", due, why, c.due, c.why)
			}
		})
	}
}

func TestParseAge(t *testing.T) {
	for _, c := range []struct {
		in   string
		want time.Duration
	}{
		{"14d", 14 * 24 * time.Hour}, {"2w", 14 * 24 * time.Hour}, {"36h", 36 * time.Hour}, {" 7d ", 7 * 24 * time.Hour},
	} {
		if got, err := ParseAge(c.in); err != nil || got != c.want {
			t.Errorf("ParseAge(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", "d", "14", "14m", "0d", "-3d", "1.5d", "fourteen days"} {
		if _, err := ParseAge(in); err == nil {
			t.Errorf("ParseAge(%q) took it", in)
		}
	}
}

func TestParseManifest_ReleaseRules(t *testing.T) {
	es, err := parseManifest([]byte(`release:
  max_ahead: 30
  max_age: 3w
repos:
  acme/plain:
    workflow: go-release.yml@v0.12.0
  acme/fast:
    workflow: go-release.yml@v0.12.0
    release: { max_age: 7d, min_changes: 2 }
  acme/quiet:
    workflow: go-release.yml@v0.12.0
    release: off
  acme/bad:
    workflow: go-release.yml@v0.12.0
    release: { max_age: soon }
`))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]entry{}
	for _, e := range es {
		got[e.repo] = e
	}
	week := 7 * 24 * time.Hour
	if r := got["acme/plain"].rules; r != (Rules{MaxAhead: 30, MaxAge: 3 * week, MinChanges: 1}) {
		t.Errorf("plain takes the file's defaults: %+v", r)
	}
	if r := got["acme/fast"].rules; r != (Rules{MaxAhead: 30, MaxAge: week, MinChanges: 2}) {
		t.Errorf("fast overrides some: %+v", r)
	}
	if r := got["acme/quiet"].rules; !r.Off {
		t.Errorf("quiet is off: %+v", r)
	}
	if b := got["acme/bad"]; b.rules != got["acme/plain"].rules || !strings.Contains(b.rulesErr, "max_age") {
		t.Errorf("a bad block keeps the defaults and says why: %+v", b)
	}

	es, err = parseManifest([]byte("repos:\n  acme/x:\n    workflow: go-release.yml\n"))
	if err != nil || len(es) != 1 || es[0].rules != DefaultRules() {
		t.Errorf("no release block anywhere: the defaults: %+v %v", es, err)
	}
	if _, err := parseManifest([]byte("release: sometimes\nrepos:\n  acme/x:\n    workflow: go-release.yml\n")); err == nil {
		t.Error("a bad top-level release block fails the read")
	}
}

func TestNextTagFor(t *testing.T) {
	for _, c := range []struct {
		latest string
		p      Pending
		want   string
	}{
		{"v1.2.3", Pending{Fixes: 2}, "v1.2.4"},
		{"v1.2.3", Pending{Feats: 1, Fixes: 2}, "v1.3.0"},
		{"v1.2.3", Pending{Breaking: 1}, "v2.0.0"},
		{"v0.4.1", Pending{Breaking: 1}, "v0.5.0"},
		{"v1.2.3", Pending{}, "v1.2.4"},
	} {
		if got := NextTagFor(c.latest, c.p); got != c.want {
			t.Errorf("NextTagFor(%s, %+v) = %s, want %s", c.latest, c.p, got, c.want)
		}
	}
}

// The watcher tallies the compare's commits and keeps the oldest's date.
func TestWatcher_TalliesUnreleasedCommits(t *testing.T) {
	f := newFake()
	f.resp["repos/acme/tool/compare/v1.2.0...main"] = `{"ahead_by":4,"html_url":"c","commits":[
		{"sha":"a1","commit":{"message":"fix: one","author":{"date":"2026-12-01T00:00:00Z"}}},
		{"sha":"a2","commit":{"message":"feat(x)!: two","author":{"date":"2026-12-02T00:00:00Z"}}},
		{"sha":"a3","commit":{"message":"chore: three","author":{"date":"2026-12-03T00:00:00Z"}}},
		{"sha":"a4","commit":{"message":"feat: four\n\nBREAKING CHANGE: gone","author":{"date":"2026-12-04T00:00:00Z"}}}]}`
	w := New(Options{Manifest: "acme/ship", API: f})
	w.Read(context.Background())
	tool := w.Snapshot().Repos[0]
	want := Pending{Breaking: 2, Fixes: 1, Oldest: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	if got := strings.Join(tool.Subjects(), "|"); got != "fix: one|feat(x)!: two|chore: three|feat: four" {
		t.Errorf("subjects = %q, want each commit's first line, oldest first", got)
	}
	if tool.Pending != want || tool.Rules != DefaultRules() {
		t.Errorf("pending = %+v rules = %+v", tool.Pending, tool.Rules)
	}
}
