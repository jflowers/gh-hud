package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/lean"
	"github.com/jflowers/gh-hud/internal/model"
)

var (
	shaA = strings.Repeat("a", 40)
	shaB = strings.Repeat("b", 40)
)

// fakeTriage is GitHub for the artifact step: PR acme/r#12 has two review
// threads, and issue 44 exists.
func fakeTriage() triageGitHub {
	return triageGitHub{
		threads: func(_ context.Context, repo string, num int) ([]prThread, error) {
			if repo != "acme/r" || num != 12 {
				return nil, errors.New("asked for the wrong PR")
			}
			return []prThread{
				{ID: "PRRT_one", Path: "a/b.go", Comments: []prComment{
					{ID: 901, OriginalLine: 40, Author: "rev", Association: "MEMBER"},
					{ID: 905, OriginalLine: 40, Author: "me", Association: "OWNER"},
				}},
				{ID: "PRRT_two", Comments: []prComment{{ID: 902, Author: "bot[bot]", Association: "NONE", Bot: true}}},
			}, nil
		},
		issue: func(_ context.Context, repo string, num int) (string, error) {
			if repo == "acme/r" && num == 44 {
				return "https://github.com/acme/r/issues/44", nil
			}
			return "", errors.New("HTTP 404")
		},
		pull: func(_ context.Context, repo string, num int, _ bool) (pullState, error) {
			if repo != "acme/r" || num != 12 {
				return pullState{}, errors.New("asked for the wrong PR")
			}
			return pullState{Head: shaA, Checks: "SUCCESS", Base: "main"}, nil
		},
	}
}

// onPR12 is fakeTriage's review threads on acme/r#12.
func onPR12(t *testing.T) []prThread {
	t.Helper()
	th, err := fakeTriage().threads(context.Background(), "acme/r", 12)
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func goldenThreads() []lean.Thread {
	return []lean.Thread{
		{CommentID: 901, Decision: "accept", Classification: "data-driven", Why: "It was <wrong> & fixed", Commit: shaA},
		{CommentID: 902, Decision: "file", Classification: "subjective", Issue: 44},
	}
}

// The hub's artifact is byte for byte what the toolkit's writer renders
// for the same items (testdata/feedback-triage-golden.ts makes the
// golden file with the toolkit's own renderFeedbackTriageArtifact): the
// line as reviewed, the reviewer, the write time, and no field 1.1.0
// doesn't define (FR-007, FR-010).
func TestRenderTriage_MatchesToolkit(t *testing.T) {
	r := Record{Repo: "acme/r", Num: 12}
	items, err := triageItems(context.Background(), fakeTriage(), r, onPR12(t), goldenThreads(), []string{"aaaaaaa fix it"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 28, 10, 11, 12, 345e6, time.UTC)
	got, err := renderTriage(r, inspection{runBranch: "feat/x", head: shaB}, items, 3, at)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "feedback-triage-1.1.0.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("artifact differs from the toolkit's:\n%s\nwant:\n%s", got, want)
	}
}

func TestTriageItems_Refused(t *testing.T) {
	r := Record{Repo: "acme/r", Num: 12}
	pushed := []string{"aaaaaaa fix it"}
	th := func(mod func(*lean.Thread)) []lean.Thread {
		t := lean.Thread{CommentID: 901, Decision: "accept", Classification: "data-driven", Commit: shaA}
		mod(&t)
		return []lean.Thread{t}
	}
	many := make([]lean.Thread, maxTriageThreads+1)
	for i := range many {
		many[i] = lean.Thread{CommentID: int64(i + 1), Decision: "reply", Classification: "subjective"}
	}
	for _, tc := range []struct {
		name    string
		g       triageGitHub
		threads []lean.Thread
		want    string
	}{
		{"too many", fakeTriage(), many, "the run listed 101 threads, more than 100"},
		{"why too long", fakeTriage(), th(func(t *lean.Thread) { t.Why = strings.Repeat("é", maxTriageWhy+1) }), "comment 901: why is longer than 1000 characters"},
		{"comment from another PR", fakeTriage(), th(func(t *lean.Thread) { t.CommentID = 777 }), "comment 777 isn't a review comment on #12"},
		{"listed twice", fakeTriage(), append(th(func(*lean.Thread) {}), th(func(*lean.Thread) {})...), "comment 901 is listed twice"},
		{"bad decision", fakeTriage(), th(func(t *lean.Thread) { t.Decision = "ignore" }), `comment 901: decision "ignore" isn't one of accept, modify, reject, ask, file, reply`},
		{"bad classification", fakeTriage(), th(func(t *lean.Thread) { t.Classification = "vibes" }), `comment 901: classification "vibes" isn't one of data-driven, subjective`},
		{"accept without commit", fakeTriage(), th(func(t *lean.Thread) { t.Commit = "" }), "comment 901: accept names no commit"},
		{"commit not pushed", fakeTriage(), th(func(t *lean.Thread) { t.Commit = shaB }), `comment 901: commit "` + shaB + `" isn't one the run pushed`},
		{"short commit", fakeTriage(), th(func(t *lean.Thread) { t.Commit = "aaaaaaa" }), `comment 901: commit "aaaaaaa" isn't one the run pushed`},
		{"file without issue", fakeTriage(), th(func(t *lean.Thread) { t.Decision, t.Commit = "file", "" }), "comment 901: file names no issue"},
		{"issue on a reply", fakeTriage(), th(func(t *lean.Thread) { t.Decision, t.Commit, t.Issue = "reply", "", 44 }), "comment 901: only a file decision names an issue"},
		{"no such issue", fakeTriage(), th(func(t *lean.Thread) { t.Decision, t.Commit, t.Issue = "file", "", 45 }), "comment 901: issue #45: HTTP 404"},
		{"why at the limit is fine but the comment isn't on the PR", fakeTriage(), th(func(t *lean.Thread) { t.CommentID, t.Why = 777, strings.Repeat("é", maxTriageWhy) }), "comment 777 isn't a review comment on #12"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, err := triageItems(context.Background(), tc.g, r, onPR12(t), tc.threads, pushed)
			if err == nil || err.Error() != tc.want || items != nil {
				t.Errorf("triageItems = %v, %v; want %q", items, err, tc.want)
			}
		})
	}
}

// A reply on a thread names the thread's first comment's author and line.
func TestTriageItems_ThreadByLaterComment(t *testing.T) {
	threads := []lean.Thread{{CommentID: 905, Decision: "reply", Classification: "subjective"}}
	items, err := triageItems(context.Background(), fakeTriage(), Record{Repo: "acme/r", Num: 12}, onPR12(t), threads, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := items[0]; got.ThreadID != "PRRT_one" || got.Reviewer != "rev" || got.ReviewerRole != "maintainer" || got.Line == nil || *got.Line != 40 {
		t.Errorf("item = %+v, want PRRT_one by rev, maintainer, line 40", got)
	}
}

func TestReviewerRole(t *testing.T) {
	for c, want := range map[prComment]string{
		{Association: "OWNER"}:                  "maintainer",
		{Association: "MEMBER"}:                 "maintainer",
		{Association: "COLLABORATOR"}:           "collaborator",
		{Association: "CONTRIBUTOR"}:            "contributor",
		{Association: "FIRST_TIME_CONTRIBUTOR"}: "contributor",
		{Association: "NONE"}:                   "external",
		{Association: "MEMBER", Bot: true}:      "bot",
	} {
		if got := reviewerRole(c); got != want {
			t.Errorf("reviewerRole(%+v) = %q, want %q", c, got, want)
		}
	}
}

// writeLeanTriage writes the next free round, atomically and 0600, in a
// checkout with the uf scaffold, and nothing elsewhere.
func TestWriteLeanTriage(t *testing.T) {
	ok := outcome{status: lean.StatusDone, threads: goldenThreads()}
	in := inspection{runBranch: "feat/x", head: shaB, runPushed: []string{"aaaaaaa fix it"}}
	newCheckout := func(t *testing.T, scaffold bool) (*Dispatcher, Record, string) {
		t.Helper()
		d := newTestDispatcher(t, "refuse")
		d.leanTriage = fakeTriage()
		dir := t.TempDir()
		art := filepath.Join(dir, triageDir)
		if scaffold {
			if err := os.MkdirAll(art, 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(art, "pr-12-round-2.json"), "{}")
			writeFile(t, filepath.Join(art, "pr-12-round-x.json"), "{}")
			writeFile(t, filepath.Join(art, "pr-120-round-9.json"), "{}")
		}
		return d, Record{Repo: "acme/r", Num: 12, Dir: dir, Task: TaskFeedback}, art
	}

	t.Run("next round", func(t *testing.T) {
		d, r, art := newCheckout(t, true)
		before := time.Now().UTC().Truncate(time.Millisecond)
		round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, ok, in)
		if err != nil || round != 3 {
			t.Fatalf("round %d, %v; want 3", round, err)
		}
		path := filepath.Join(art, "pr-12-round-3.json")
		fi, err := os.Stat(path)
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("artifact %v (%v), want a 0600 file", fi, err)
		}
		b, _ := os.ReadFile(path)
		var a triageArtifact
		if err := jsonUnmarshalStrict(b, &a); err != nil {
			t.Fatalf("artifact doesn't parse: %v\n%s", err, b)
		}
		at, err := time.Parse(time.RFC3339Nano, a.Timestamp)
		if err != nil || at.Before(before) || at.After(time.Now()) {
			t.Errorf("timestamp %q (%v), want the write time", a.Timestamp, err)
		}
		if a.Payload.Round != 3 || len(a.Payload.Items) != 2 || a.Payload.PRURL != "https://github.com/acme/r/pull/12" || a.Context.Commit != shaB {
			t.Errorf("artifact = %+v", a)
		}
		if ents, _ := os.ReadDir(art); len(ents) != 4 {
			t.Errorf("%d files, want the three plus round 3 (no temp file left)", len(ents))
		}
	})
	t.Run("no scaffold", func(t *testing.T) {
		d, r, art := newCheckout(t, false)
		d.leanTriage.threads = func(context.Context, string, int) ([]prThread, error) {
			t.Error("read GitHub for a repo without the scaffold")
			return nil, nil
		}
		if round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, ok, in); round != 0 || err != nil {
			t.Errorf("round %d, %v; want 0, nil", round, err)
		}
		if _, err := os.Stat(art); !os.IsNotExist(err) {
			t.Errorf("wrote %s: %v", art, err)
		}
	})
	t.Run("invalid threads write nothing", func(t *testing.T) {
		d, r, art := newCheckout(t, true)
		bad := ok
		bad.threads = []lean.Thread{{CommentID: 777, Decision: "reply", Classification: "subjective"}}
		round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, bad, in)
		if err == nil || err.Error() != "comment 777 isn't a review comment on #12" || round != 0 {
			t.Errorf("round %d, %v; want the refusal", round, err)
		}
		if _, err := os.Stat(filepath.Join(art, "pr-12-round-3.json")); !os.IsNotExist(err) {
			t.Error("wrote an artifact for an invalid list")
		}
	})
	resolve := func(d *Dispatcher, ids ...string) {
		d.leanTriage.threads = func(ctx context.Context, repo string, num int) ([]prThread, error) {
			th, err := fakeTriage().threads(ctx, repo, num)
			for i := range th {
				th[i].Resolved = slices.Contains(ids, th[i].ID)
			}
			return th, err
		}
	}
	t.Run("nothing decided, every thread resolved", func(t *testing.T) {
		d, r, _ := newCheckout(t, true)
		resolve(d, "PRRT_one", "PRRT_two")
		if round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, outcome{status: lean.StatusNothing}, in); round != 0 || err != nil {
			t.Errorf("round %d, %v; want 0, nil", round, err)
		}
	})
	// FR-011 (#987): nothing to do can't leave an unresolved thread
	// unanswered, scaffold or not.
	t.Run("nothing decided, a thread unanswered", func(t *testing.T) {
		for _, scaffold := range []bool{true, false} {
			d, r, _ := newCheckout(t, scaffold)
			resolve(d, "PRRT_one")
			round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, outcome{status: lean.StatusNothing}, in)
			if err == nil || err.Error() != "the agent reported nothing to do, but it answered none of the unresolved threads PRRT_two" || round != 0 {
				t.Errorf("scaffold %v: round %d, %v; want the refusal", scaffold, round, err)
			}
		}
	})
	t.Run("nothing decided, threads answered by replies", func(t *testing.T) {
		d, r, art := newCheckout(t, true)
		replies := outcome{status: lean.StatusNothing, threads: []lean.Thread{
			{CommentID: 905, Decision: "reply", Classification: "subjective"},
			{CommentID: 902, Decision: "reject", Classification: "subjective"},
		}}
		if round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, replies, in); round != 3 || err != nil {
			t.Errorf("round %d, %v; want 3", round, err)
		}
		if _, err := os.Stat(filepath.Join(art, "pr-12-round-3.json")); err != nil {
			t.Error(err)
		}
	})
	// #990: a read that fails writes nothing, and the outcome is unchecked.
	t.Run("threads unreadable", func(t *testing.T) {
		d, r, art := newCheckout(t, true)
		d.leanTriage.threads = func(context.Context, string, int) ([]prThread, error) { return nil, errors.New("offline") }
		round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, ok, in)
		var unchecked uncheckedError
		if !errors.As(err, &unchecked) || err.Error() != "read the review threads of #12: offline" || round != 0 {
			t.Errorf("round %d, %v; want the unchecked read", round, err)
		}
		if _, err := os.Stat(filepath.Join(art, "pr-12-round-3.json")); !os.IsNotExist(err) {
			t.Error("wrote an artifact without the read")
		}
	})
	t.Run("checkout gone is unchecked", func(t *testing.T) {
		d, r, _ := newCheckout(t, true)
		r.Dir = filepath.Join(r.Dir, "gone")
		round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, ok, in)
		var unchecked uncheckedError
		if !errors.As(err, &unchecked) || !strings.HasPrefix(err.Error(), "find the next round: ") || round != 0 {
			t.Errorf("round %d, %v; want the unchecked round lookup", round, err)
		}
	})
	t.Run("write refused is unchecked", func(t *testing.T) {
		d, r, art := newCheckout(t, true)
		if err := os.Chmod(art, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(art, 0o755) })
		round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, ok, in)
		var unchecked uncheckedError
		if !errors.As(err, &unchecked) || !strings.HasPrefix(err.Error(), "write round 3: ") || round != 0 {
			t.Errorf("round %d, %v; want the unchecked write", round, err)
		}
		if _, err := os.Stat(filepath.Join(art, "pr-12-round-3.json")); !os.IsNotExist(err) {
			t.Error("wrote round 3 into a read-only directory")
		}
	})
	t.Run("too many threads read nothing", func(t *testing.T) {
		d, r, _ := newCheckout(t, true)
		d.leanTriage.threads = func(context.Context, string, int) ([]prThread, error) {
			t.Error("read GitHub for a list over the cap")
			return nil, nil
		}
		long := ok
		long.threads = make([]lean.Thread, maxTriageThreads+1)
		for i := range long.threads {
			long.threads[i] = lean.Thread{CommentID: int64(i + 1), Decision: "reply", Classification: "subjective"}
		}
		if _, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, long, in); err == nil || err.Error() != "the run listed 101 threads, more than 100" {
			t.Errorf("err = %v, want the cap", err)
		}
	})
	t.Run("pushed but listed nothing", func(t *testing.T) {
		d, r, _ := newCheckout(t, true)
		round, err := d.writeLeanTriage(context.Background(), d.localMachine(), r, outcome{status: lean.StatusDone}, in)
		if err == nil || err.Error() != "the run pushed fixes but listed no threads" || round != 0 {
			t.Errorf("round %d, %v; want the refusal", round, err)
		}
	})
}

// jsonUnmarshalStrict refuses a field v doesn't have, so an artifact
// with a property 1.1.0 doesn't define fails.
func jsonUnmarshalStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// commitAll commits everything in dir as msg and returns the commit.
func commitAll(t *testing.T, dir, msg string) string {
	t.Helper()
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", msg)
	return strings.TrimSpace(gitRun(t, dir, "rev-parse", "HEAD"))
}

// droppedCommits passes a push that keeps the pre-run head's work, rebased
// or not, and names the commits one dropped (FR-006).
func TestDroppedCommits(t *testing.T) {
	setup := func(t *testing.T) (dir, base, start string) {
		t.Helper()
		_, dir = setupClone(t)
		base = strings.TrimSpace(gitRun(t, dir, "rev-parse", "HEAD"))
		gitRun(t, dir, "checkout", "-q", "-b", "pr")
		writeFile(t, filepath.Join(dir, "p1.txt"), "p1\n")
		commitAll(t, dir, "pr one")
		writeFile(t, filepath.Join(dir, "a.txt"), "one\npr two\n")
		start = commitAll(t, dir, "pr two")
		return dir, base, start
	}
	// newBase moves main past base with a change to a.txt, conflicting
	// with "pr two" when conflict is set.
	newBase := func(t *testing.T, dir, base string, conflict bool) {
		t.Helper()
		gitRun(t, dir, "checkout", "-q", "-B", "main", base)
		if conflict {
			writeFile(t, filepath.Join(dir, "a.txt"), "one\nmain\n")
		} else {
			writeFile(t, filepath.Join(dir, "m.txt"), "m\n")
		}
		commitAll(t, dir, "main moves")
		gitRun(t, dir, "checkout", "-q", "pr")
	}
	d := newTestDispatcher(t, "refuse")
	m := d.localMachine()
	ctx := context.Background()

	t.Run("fast-forward", func(t *testing.T) {
		dir, _, start := setup(t)
		writeFile(t, filepath.Join(dir, "p3.txt"), "p3\n")
		end := commitAll(t, dir, "pr three")
		if got, err := droppedCommits(ctx, m, dir, start, end); err != nil || got != nil {
			t.Errorf("dropped %q, %v; want none", got, err)
		}
	})
	t.Run("clean rebase", func(t *testing.T) {
		dir, base, start := setup(t)
		newBase(t, dir, base, false)
		gitRun(t, dir, "rebase", "-q", "main")
		end := strings.TrimSpace(gitRun(t, dir, "rev-parse", "HEAD"))
		if got, err := droppedCommits(ctx, m, dir, start, end); err != nil || got != nil {
			t.Errorf("dropped %q, %v; want none", got, err)
		}
	})
	t.Run("rebase that resolved a conflict", func(t *testing.T) {
		dir, base, start := setup(t)
		newBase(t, dir, base, true)
		gitRun(t, dir, "checkout", "-q", "-B", "pr", "main")
		gitRun(t, dir, "cherry-pick", start+"~1")
		writeFile(t, filepath.Join(dir, "a.txt"), "one\nmain\npr two\n")
		end := commitAll(t, dir, "pr two")
		if got, err := droppedCommits(ctx, m, dir, start, end); err != nil || got != nil {
			t.Errorf("dropped %q, %v; want none", got, err)
		}
	})
	t.Run("dropped a commit", func(t *testing.T) {
		dir, base, start := setup(t)
		newBase(t, dir, base, false)
		gitRun(t, dir, "checkout", "-q", "-B", "pr", "main")
		gitRun(t, dir, "cherry-pick", start+"~1")
		end := strings.TrimSpace(gitRun(t, dir, "rev-parse", "HEAD"))
		short := strings.TrimSpace(gitRun(t, dir, "rev-parse", "--short", start))
		got, err := droppedCommits(ctx, m, dir, start, end)
		if err != nil || !slices.Equal(got, []string{short + " pr two"}) {
			t.Errorf("dropped %q, %v; want [%s pr two]", got, err, short)
		}
	})
	t.Run("not a commit", func(t *testing.T) {
		dir, _, start := setup(t)
		if _, err := droppedCommits(ctx, m, dir, start, "HEAD"); err == nil {
			t.Error("checked a ref that isn't a sha")
		}
		if _, err := droppedCommits(ctx, m, dir, start, shaA); err == nil {
			t.Error("checked a commit the checkout doesn't have")
		}
	})
}

func TestJudgeLeanPush(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	_, dir := setupClone(t)
	head := strings.TrimSpace(gitRun(t, dir, "rev-parse", "HEAD"))
	zero := 0
	r := Record{Task: TaskCI, Num: 12, Dir: dir, StartHead: head}
	for _, tc := range []struct {
		name    string
		status  string
		in      inspection
		code    int // -1: unknown
		result  string
		reason  string
		summary string
	}{
		{"done and pushed", lean.StatusDone, inspection{head: head, runPushed: []string{"abc1234 fix"}}, 0, lean.StatusDone, "", "ok"},
		{"done with nothing pushed", lean.StatusDone, inspection{head: head}, 1, lean.StatusFailed, "reported done but pushed nothing", "ok"},
		{"nothing pushed nothing", lean.StatusNothing, inspection{head: head}, 0, lean.StatusNothing, "", "ok"},
		{"nothing but pushed", lean.StatusNothing, inspection{head: head, runPushed: []string{"abc1234 fix"}}, 0, lean.StatusDone, "", "[Recorded as done: the agent reported nothing to do, but pushed 1 commit(s).]\n\nok"},
		{"inspection didn't run", lean.StatusDone, inspection{err: busySkip}, -1, "", "couldn't check what the run pushed: " + busySkip, "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := judgeLeanPush(context.Background(), d.localMachine(), r, outcome{code: &zero, status: tc.status, summary: "ok"}, tc.in)
			got := -1
			if o.code != nil {
				got = *o.code
			}
			if got != tc.code || runResult(Record{Agent: "claude"}, o) != tc.result || o.reason != tc.reason || o.summary != tc.summary {
				t.Errorf("code %d result %q reason %q summary %q; want %d %q %q %q", got, runResult(Record{Agent: "claude"}, o), o.reason, o.summary, tc.code, tc.result, tc.reason, tc.summary)
			}
		})
	}
}

// The newest review-council dispatch for the PR names the correlation
// id; other PRs, other commands, and malformed ids don't count.
func TestReviewCorrelation(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	dir := t.TempDir()
	art := filepath.Join(dir, ".uf", "artifacts", "dispatch")
	if err := os.MkdirAll(art, 0o755); err != nil {
		t.Fatal(err)
	}
	artifact := func(name, at, command string, pr int, corr string) {
		writeFile(t, filepath.Join(art, name+".json"), `{
  "hero": "the-divisor",
  "timestamp": "`+at+`",
  "context": {
    "correlation_id": "`+corr+`"
  },
  "payload": {
    "command": "`+command+`",
    "input_context": {
      "kind": "pr",
      "pr_number": `+strconv.Itoa(pr)+`
    }
  }
}
`)
	}
	const (
		older = "11111111-1111-4111-8111-111111111111"
		newer = "22222222-2222-4222-8222-222222222222"
	)
	artifact("a", "2026-12-20T10:00:00.000Z", "review-council", 12, older)
	artifact("b", "2026-12-21T10:00:00.000Z", "review-council", 12, newer)
	artifact("c", "2026-12-22T10:00:00.000Z", "address-feedback", 12, "33333333-3333-4333-8333-333333333333")
	artifact("d", "2026-12-23T10:00:00.000Z", "review-council", 120, "44444444-4444-4444-8444-444444444444")
	artifact("e", "2026-12-24T10:00:00.000Z", "review-council", 12, "not-a-uuid")
	if got := reviewCorrelation(context.Background(), d.localMachine(), dir, 12); got != newer {
		t.Errorf("correlation = %q, want %s", got, newer)
	}
	if got := reviewCorrelation(context.Background(), d.localMachine(), dir, 13); got != "" {
		t.Errorf("correlation for a PR with no review = %q, want none", got)
	}
	if got := reviewCorrelation(context.Background(), d.localMachine(), t.TempDir(), 12); got != "" {
		t.Errorf("correlation without artifacts = %q, want none", got)
	}
}

func TestRunResultAndPR(t *testing.T) {
	zero, one := 0, 1
	for _, tc := range []struct {
		name   string
		r      Record
		o      outcome
		in     inspection
		result string
		pr     int
	}{
		{"unknown", Record{}, outcome{}, inspection{}, "", 0},
		{"opencode ok", Record{Task: TaskIssue}, outcome{code: &zero}, inspection{}, "done", 0},
		{"opencode failed", Record{Task: TaskCI, Num: 8}, outcome{code: &one}, inspection{runPushed: []string{"x"}}, "failed", 8},
		{"opencode ci pushed", Record{Task: TaskCI, Num: 8}, outcome{code: &zero}, inspection{runPushed: []string{"x"}}, "done", 8},
		{"opencode ci pushed nothing", Record{Task: TaskCI, Num: 8}, outcome{code: &zero}, inspection{}, "done", 0},
		{"lean issue", Record{Task: TaskIssue, Agent: "claude", Num: 7}, outcome{code: &zero, status: "done", pr: 40}, inspection{}, "done", 40},
		{"lean nothing", Record{Task: TaskCI, Agent: "claude", Num: 8}, outcome{code: &zero, status: "nothing", pr: 8}, inspection{}, "nothing", 8},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := runResult(tc.r, tc.o); got != tc.result {
				t.Errorf("result = %q, want %q", got, tc.result)
			}
			if got := runPR(tc.r, tc.o, tc.in); got != tc.pr {
				t.Errorf("pr = %d, want %d", got, tc.pr)
			}
		})
	}
}

// leanPRRun dispatches task@claude on PR acme/r#12 with a fake claude
// that runs script and a fake gh that checks the PR out as pr-head, and
// waits for the run to finish. prep readies the checkout first.
func leanPRRun(t *testing.T, task Task, script string, prep func(dir string)) (Record, Record, string) {
	t.Helper()
	d, co := leanDispatcher(t, script)
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}, PermissionMode: "auto", Tasks: []string{"issue", string(task)}}}
	d.leanTriage = fakeTriage()
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "gh"), "#!/bin/sh\n[ \"$1 $2\" = 'pr checkout' ] || exit 1\nexec git checkout -q -b pr-head\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if prep != nil {
		prep(co.Dir)
	}
	pr := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 12, URL: "https://github.com/acme/r/pull/12", CI: model.CIFail}
	rec, err := d.DispatchIn(context.Background(), Task(string(task)+"@claude"), pr, d.localMachine(), co, false)
	if err != nil {
		t.Fatal(err)
	}
	return rec, waitRun(t, d), co.Dir
}

// leanCommit is the fake claude's commit and push of a fix.
const leanCommit = `printf 'fixed\n' >fix.txt
git add fix.txt && git -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false commit -q -m 'fix it'
git push -q upstream HEAD:pr-head
sha=$(git rev-parse HEAD)
`

// A lean ci run starts on the PR's head (FR-002), and its Record names
// the harness, model, result, PR, end head and usage
// (run-record-harness FR-001 to FR-003).
func TestLean_CIRunOnThePRHead(t *testing.T) {
	if testing.Short() {
		t.Skip("runs git and a fake claude")
	}
	out := t.TempDir()
	rec, got, dir := leanPRRun(t, TaskCI, `git rev-parse --abbrev-ref HEAD >`+out+`/branch
`+leanCommit+`printf '%s\n' '{"type":"system","subtype":"init","model":"claude-x-1"}'
printf '%s\n' '{"type":"result","is_error":false,"num_turns":5,"total_cost_usd":0.25,"usage":{"input_tokens":10,"output_tokens":2},"result":"Fixed.\nrun-result: {\"status\":\"done\",\"pr\":12}"}'
`, nil)
	if rec.Harness != HarnessLean || !validSHA(rec.StartHead) {
		t.Errorf("harness %q start %q, want lean and a start head", rec.Harness, rec.StartHead)
	}
	if b, _ := os.ReadFile(out + "/branch"); strings.TrimSpace(string(b)) != "pr-head" {
		t.Errorf("the agent started on %q, want the PR head pr-head", b)
	}
	end := strings.TrimSpace(gitRun(t, dir, "rev-parse", "pr-head"))
	if got.ExitCode == nil || *got.ExitCode != 0 || got.Result != lean.StatusDone || got.PR != 12 || got.EndHead != end || got.Model != "claude-x-1" {
		t.Errorf("record = exit %v result %q pr %d end %q model %q (%s); want done on #12 at %s by claude-x-1", got.ExitCode, got.Result, got.PR, got.EndHead, got.Model, got.FailReason, end)
	}
	if len(got.Pushed) != 1 || !strings.HasSuffix(got.Pushed[0], " fix it") {
		t.Errorf("pushed = %q, want the fix", got.Pushed)
	}
	if want := (RunUsage{Input: 10, Output: 2, Cost: 0.25, Steps: 5, Sessions: 1}); got.Usage == nil || *got.Usage != want {
		t.Errorf("usage = %+v, want %+v", got.Usage, want)
	}
	if got.DispatchCorrelation != "" || got.Round != 0 {
		t.Errorf("a ci run has correlation %q round %d, want none", got.DispatchCorrelation, got.Round)
	}
}

// A PR-task run that says done but pushed nothing fails (FR-006).
func TestLean_DoneWithoutPushFails(t *testing.T) {
	if testing.Short() {
		t.Skip("runs git and a fake claude")
	}
	_, got, _ := leanPRRun(t, TaskRebase, `printf '%s\n' '{"type":"result","is_error":false,"result":"Rebased.\nrun-result: {\"status\":\"done\",\"pr\":12}"}'
`, nil)
	if got.ExitCode == nil || *got.ExitCode != 1 || got.Result != lean.StatusFailed || got.FailReason != "reported done but pushed nothing" {
		t.Errorf("record = exit %v result %q reason %q; want failed, reported done but pushed nothing", got.ExitCode, got.Result, got.FailReason)
	}
}

// A lean feedback run keeps the review dispatch it answers and leaves
// its feedback-triage round (FR-007; run-record-harness FR-002).
func TestLean_FeedbackRunLeavesItsRound(t *testing.T) {
	if testing.Short() {
		t.Skip("runs git and a fake claude")
	}
	const corr = "22222222-2222-4222-8222-222222222222"
	_, got, dir := leanPRRun(t, TaskFeedback, leanCommit+`printf '%s\n' "{\"type\":\"result\",\"is_error\":false,\"result\":\"Done.\\nrun-result: {\\\"status\\\":\\\"done\\\",\\\"pr\\\":12,\\\"threads\\\":[{\\\"comment_id\\\":901,\\\"decision\\\":\\\"accept\\\",\\\"classification\\\":\\\"data-driven\\\",\\\"commit\\\":\\\"$sha\\\"}]}\"}"
`, func(dir string) {
		if err := os.WriteFile(filepath.Join(dir, ".git", "info", "exclude"), []byte(".uf/\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		art := filepath.Join(dir, ".uf", "artifacts", "dispatch")
		if err := os.MkdirAll(art, 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(art, corr+".json"), `{"timestamp": "2026-12-21T10:00:00.000Z", "context": {"correlation_id": "`+corr+`"}, "payload": {"command": "review-council", "input_context": {"pr_number": 12}}}`)
	})
	if got.ExitCode == nil || *got.ExitCode != 0 || got.Round != 1 || got.DispatchCorrelation != corr {
		t.Fatalf("record = exit %v round %d correlation %q (%s); want ok, round 1, %s", got.ExitCode, got.Round, got.DispatchCorrelation, got.FailReason, corr)
	}
	b, err := os.ReadFile(filepath.Join(dir, triageDir, "pr-12-round-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var a triageArtifact
	if err := jsonUnmarshalStrict(b, &a); err != nil || len(a.Payload.Items) != 1 || a.Payload.Items[0].ThreadID != "PRRT_one" {
		t.Errorf("artifact = %+v (%v), want PRRT_one", a.Payload.Items, err)
	}
}

// A PR task answers for its own PR (FR-005); an issue run must open one.
func TestReadLean_PRTasks(t *testing.T) {
	res := func(status string, pr int) string {
		return `{"type":"result","is_error":false,"result":"x\nrun-result: {\"status\":\"` + status + `\",\"pr\":` + strconv.Itoa(pr) + `}"}`
	}
	for _, tc := range []struct {
		name   string
		task   Task
		log    string
		code   int
		status string
		reason string
	}{
		{"own PR", TaskFeedback, res("done", 12), 0, "done", ""},
		{"nothing on its own PR", TaskCI, res("nothing", 12), 0, "nothing", ""},
		{"another PR", TaskFeedback, res("done", 13), 1, "failed", "the agent named pull request #13, not this run's #12"},
		{"issue reports nothing", TaskIssue, res("nothing", 12), 1, "failed", "the agent reported nothing to do, but an issue run must open a pull request"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "log")
			writeFile(t, log, tc.log)
			writeFile(t, lean.ExitFile(log), "0")
			read := func(context.Context, string, int) (lean.Pull, string, error) {
				if tc.task.onPRHead() {
					t.Error("a PR task read the pull request")
				}
				return lean.Pull{State: "open", UpdatedAt: time.Now()}, "", nil
			}
			o := readLean(context.Background(), Record{Task: tc.task, Repo: "acme/r", Num: 12, Log: log, StartedAt: time.Now()}, time.Hour, readLocal, read)
			if o.code == nil || *o.code != tc.code || o.status != tc.status || o.reason != tc.reason {
				t.Errorf("code %v status %q reason %q; want %d %q %q", o.code, o.status, o.reason, tc.code, tc.status, tc.reason)
			}
		})
	}
}

// An opencode run's record names its harness and, for feedback, its
// review dispatch from launch on, in state and in Runs
// (run-record-harness FR-001, FR-002).
func TestSetStart_HarnessAndCorrelation(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	rec := Record{Task: TaskFeedback, Ref: "acme/r#12", Dir: "/x", StartedAt: time.Now().UTC()}
	d.mu.Lock()
	d.records = append(d.records, rec)
	d.mu.Unlock()
	const corr = "22222222-2222-4222-8222-222222222222"
	rec = d.setStart(rec, shaA, "", corr)
	got := d.snapshot()[0]
	if rec.Harness != HarnessOpencode || got.Harness != HarnessOpencode || got.Agent != "" || got.DispatchCorrelation != corr {
		t.Errorf("record = %+v / %+v; want opencode with %s", rec, got, corr)
	}
	if runs := d.Runs(context.Background()); len(runs) != 1 || runs[0].Harness != HarnessOpencode || runs[0].DispatchCorrelation != corr {
		t.Errorf("runs = %+v", runs)
	}
}

// An opencode run's model is its last assistant message's provider and
// model.
func TestJudgeSession_Model(t *testing.T) {
	o, err := judgeSession(`{"messages":[
{"info":{"role":"assistant","providerID":"anthropic","modelID":"old"},"parts":[]},
{"info":{"role":"user"},"parts":[]},
{"info":{"role":"assistant","providerID":"anthropic","modelID":"claude-x-1","finish":"stop"},"parts":[{"type":"text","text":"done"}]}]}`)
	if err != nil || o.model != "anthropic/claude-x-1" {
		t.Errorf("model = %q, %v; want anthropic/claude-x-1", o.model, err)
	}
}

// The auto pass starts the opencode ci task on a red PR, never ci@claude,
// even with ci in the agent's tasks (FR-008).
func TestAutoPlan_NeverLean(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Orgs: []string{"acme"}, Tasks: []string{"issue", "feedback", "ci", "rebase"}}}
	d.opts.Tasks = config.DefaultDispatch()
	ci := d.opts.Tasks[string(TaskCI)]
	ci.Auto, ci.Orgs = true, []string{"acme"}
	d.opts.Tasks[string(TaskCI)] = ci
	pr := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 8, CI: model.CIFail, Cats: model.CatMy, Author: "me"}
	if got := pipelineTasks(pr, d.opts.Tasks); !slices.Equal(got, []Task{TaskCI}) {
		t.Errorf("auto tasks = %v, want [ci]", got)
	}
	for _, row := range d.Plan([]model.Item{pr}, nil) {
		if taskAgent(row.Task) != "" || taskAgent(row.Stage.Task) != "" {
			t.Errorf("the auto plan holds a lean task: %+v", row)
		}
	}
}

// ghReviewThreads reads every page of a PR's review threads, mapping
// each comment's line as reviewed, author and association.
func TestGHReviewThreads(t *testing.T) {
	page := func(next bool, cursor, nodes string) []byte {
		return []byte(`{"data":{"repository":{"pullRequest":{"reviewThreads":{"pageInfo":{"hasNextPage":` + strconv.FormatBool(next) + `,"endCursor":"` + cursor + `"},"nodes":[` + nodes + `]}}}}}`)
	}
	var calls [][]string
	c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, args)
		if len(calls) == 1 {
			return page(true, "c1", `{"id":"PRRT_one","path":"a/b.go","comments":{"nodes":[{"databaseId":901,"originalLine":40,"authorAssociation":"MEMBER","author":{"__typename":"User","login":"rev"}}]}}`), nil
		}
		return page(false, "", `{"id":"PRRT_two","path":"","comments":{"nodes":[{"databaseId":902,"originalLine":null,"authorAssociation":"NONE","author":{"__typename":"Bot","login":"bot"}},{"databaseId":903,"author":null}]}}`), nil
	})
	got, err := ghReviewThreads(context.Background(), c, "acme/r", 12)
	if err != nil {
		t.Fatal(err)
	}
	want := []prThread{
		{ID: "PRRT_one", Path: "a/b.go", Comments: []prComment{{ID: 901, OriginalLine: 40, Author: "rev", Association: "MEMBER"}}},
		{ID: "PRRT_two", Comments: []prComment{{ID: 902, Author: "bot", Association: "NONE", Bot: true}, {ID: 903}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("threads = %+v, want %+v", got, want)
	}
	if len(calls) != 2 || !slices.Contains(calls[0], "owner=acme") || !slices.Contains(calls[0], "name=r") || !slices.Contains(calls[0], "num=12") || slices.Contains(calls[0], "cursor=c1") || !slices.Contains(calls[1], "cursor=c1") {
		t.Errorf("gh calls = %q, want two pages, the second after c1", calls)
	}

	t.Run("refusals", func(t *testing.T) {
		offline := gh.NewWithRunner(func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") })
		if _, err := ghReviewThreads(context.Background(), offline, "acme/r", 12); err == nil || err.Error() != "offline" {
			t.Errorf("err = %v, want offline", err)
		}
		if _, err := ghReviewThreads(context.Background(), offline, "acme/r/x", 12); err == nil || err.Error() != `repo "acme/r/x" isn't owner/name` {
			t.Errorf("err = %v, want the repo refused", err)
		}
		endless := gh.NewWithRunner(func(context.Context, ...string) ([]byte, error) { return page(true, "c", ""), nil })
		if _, err := ghReviewThreads(context.Background(), endless, "acme/r", 12); err == nil || err.Error() != "more than 10 pages of review threads" {
			t.Errorf("err = %v, want the page cap", err)
		}
	})
}

func TestGHIssueURL(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		err        error
		url, want  string
	}{
		{"issue", `{"html_url":"https://github.com/acme/r/issues/44","pull_request":null}`, nil, "https://github.com/acme/r/issues/44", ""},
		{"pull request", `{"html_url":"https://github.com/acme/r/pull/44","pull_request":{"url":"x"}}`, nil, "", "#44 is a pull request"},
		{"missing", "", errors.New("HTTP 404"), "", "HTTP 404"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
				if !slices.Equal(args, []string{"api", "repos/acme/r/issues/44"}) {
					t.Errorf("gh %q", args)
				}
				return []byte(tc.body), tc.err
			})
			url, err := ghIssueURL(context.Background(), c, "acme/r", 44)
			if url != tc.url || (err == nil) != (tc.want == "") || (err != nil && err.Error() != tc.want) {
				t.Errorf("= %q, %v; want %q, %q", url, err, tc.url, tc.want)
			}
		})
	}
}

// A ci or rebase run's "nothing" is checked against GitHub (FR-011, #987).
func TestCheckNothing(t *testing.T) {
	nothing := func() outcome { z := 0; return outcome{code: &z, status: lean.StatusNothing, summary: "s"} }
	for _, tc := range []struct {
		name   string
		task   Task
		st     pullState
		err    error
		code   int // -1 unknown
		reason string
	}{
		{"ci green", TaskCI, pullState{Head: shaA, Checks: "SUCCESS"}, nil, 0, ""},
		{"ci no checks", TaskCI, pullState{Head: shaA}, nil, 0, ""},
		{"ci failing", TaskCI, pullState{Head: shaA, Checks: "FAILURE"}, nil, 1, "the agent reported nothing to do, but the head's checks are failure"},
		{"ci erroring", TaskCI, pullState{Head: shaA, Checks: "ERROR"}, nil, 1, "the agent reported nothing to do, but the head's checks are error"},
		{"ci pending", TaskCI, pullState{Head: shaA, Checks: "PENDING"}, nil, -1, "couldn't check the agent's nothing-to-do: the head's checks are still running"},
		{"head moved", TaskCI, pullState{Head: shaB, Checks: "SUCCESS"}, nil, -1, "couldn't check the agent's nothing-to-do: #12's head moved to bbbbbbb during the run"},
		{"read fails", TaskRebase, pullState{}, errors.New("HTTP 502"), -1, "couldn't check the agent's nothing-to-do on #12: HTTP 502"},
		{"rebase current", TaskRebase, pullState{Head: shaA, Base: "main", Checks: "FAILURE"}, nil, 0, ""},
		{"rebase behind", TaskRebase, pullState{Head: shaA, Base: "main", Behind: 3}, nil, 1, "the agent reported nothing to do, but the branch is 3 commit(s) behind main"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked []bool
			g := triageGitHub{pull: func(_ context.Context, repo string, num int, behind bool) (pullState, error) {
				if repo != "acme/r" || num != 12 {
					t.Errorf("read %s#%d", repo, num)
				}
				asked = append(asked, behind)
				return tc.st, tc.err
			}}
			o := checkNothing(context.Background(), g, Record{Task: tc.task, Repo: "acme/r", Num: 12, StartHead: shaA}, nothing())
			code := -1
			if o.code != nil {
				code = *o.code
			}
			if code != tc.code || o.reason != tc.reason || o.summary != "s" {
				t.Errorf("code %d reason %q summary %q; want %d %q", code, o.reason, o.summary, tc.code, tc.reason)
			}
			if !slices.Equal(asked, []bool{tc.task == TaskRebase}) {
				t.Errorf("reads %v, want one, behind only for rebase", asked)
			}
		})
	}
}

// judgeLeanAfter checks a ci run's nothing, and turns a feedback triage
// that couldn't be checked into an unknown outcome, a refused one into a
// failure (#987, #990).
func TestJudgeLeanAfter_NothingAndUnchecked(t *testing.T) {
	ok := func(status string) outcome { z := 0; return outcome{code: &z, status: status} }
	in := inspection{head: shaA}
	t.Run("ci nothing on failing checks", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		d.leanTriage = fakeTriage()
		d.leanTriage.pull = func(context.Context, string, int, bool) (pullState, error) {
			return pullState{Head: shaA, Checks: "FAILURE"}, nil
		}
		o := d.judgeLeanAfter(context.Background(), d.localMachine(), Record{Task: TaskCI, Repo: "acme/r", Num: 12, StartHead: shaA}, ok(lean.StatusNothing), in)
		if o.code == nil || *o.code != 1 || o.reason != "the agent reported nothing to do, but the head's checks are failure" {
			t.Errorf("code %v reason %q; want the failure", o.code, o.reason)
		}
	})
	t.Run("feedback unreadable is unknown", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		o := d.judgeLeanAfter(context.Background(), d.localMachine(), Record{Task: TaskFeedback, Repo: "acme/r", Num: 12, Dir: t.TempDir(), StartHead: shaA}, ok(lean.StatusNothing), in)
		if o.code != nil || o.reason != "couldn't check the feedback triage: read the review threads of #12: test: GitHub isn't reachable" {
			t.Errorf("code %v reason %q; want unknown", o.code, o.reason)
		}
	})
	t.Run("feedback refused is failed", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		d.leanTriage = fakeTriage()
		o := d.judgeLeanAfter(context.Background(), d.localMachine(), Record{Task: TaskFeedback, Repo: "acme/r", Num: 12, Dir: t.TempDir(), StartHead: shaA}, ok(lean.StatusNothing), in)
		if o.code == nil || *o.code != 1 || o.reason != "feedback triage: the agent reported nothing to do, but it answered none of the unresolved threads PRRT_one, PRRT_two" {
			t.Errorf("code %v reason %q; want the refusal", o.code, o.reason)
		}
	})
}

func TestGHPullState(t *testing.T) {
	pr := `{"data":{"repository":{"pullRequest":{"headRefOid":"` + shaA + `","baseRefName":"release/1","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"FAILURE"}}}]}}}}}`
	t.Run("checks only", func(t *testing.T) {
		var calls int
		c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
			calls++
			if !slices.Contains(args, "num=12") {
				t.Errorf("gh %q", args)
			}
			return []byte(pr), nil
		})
		st, err := ghPullState(context.Background(), c, "acme/r", 12, false)
		if err != nil || st != (pullState{Head: shaA, Checks: "FAILURE", Base: "release/1"}) || calls != 1 {
			t.Errorf("= %+v, %v after %d calls", st, err, calls)
		}
	})
	t.Run("behind", func(t *testing.T) {
		c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
			if args[1] == "graphql" {
				return []byte(pr), nil
			}
			if want := []string{"api", "repos/acme/r/compare/release%2F1..." + shaA}; !slices.Equal(args, want) {
				t.Errorf("gh %q, want %q", args, want)
			}
			return []byte(`{"behind_by":2}`), nil
		})
		st, err := ghPullState(context.Background(), c, "acme/r", 12, true)
		if err != nil || st.Behind != 2 {
			t.Errorf("= %+v, %v; want 2 behind", st, err)
		}
	})
	t.Run("refusals", func(t *testing.T) {
		for _, tc := range []struct{ name, graphql, compare, want string }{
			{"no head", `{"data":{"repository":{"pullRequest":{"headRefOid":"","baseRefName":"main"}}}}`, "", `#12 has head "" and base "main"`},
			{"no behind_by", pr, `{}`, "comparing #12 with release/1 gave no behind_by"},
		} {
			c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
				if args[1] == "graphql" {
					return []byte(tc.graphql), nil
				}
				return []byte(tc.compare), nil
			})
			if _, err := ghPullState(context.Background(), c, "acme/r", 12, true); err == nil || err.Error() != tc.want {
				t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
			}
		}
	})
}
