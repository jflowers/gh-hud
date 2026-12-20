package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

// fakeRuns answers the runs list and each run's jobs.
type fakeRuns struct {
	runs  []ghRun
	jobs  map[int64][]ghJob
	total int // 0: len(runs)
	paths []string
}

func (f *fakeRuns) rest(_ context.Context, path string, out any) error {
	f.paths = append(f.paths, path)
	var body any
	switch {
	case strings.Contains(path, "/jobs"):
		var id int64
		if _, err := fmt.Sscanf(path[strings.Index(path, "runs/")+5:], "%d", &id); err != nil {
			return err
		}
		body = map[string]any{"jobs": f.jobs[id]}
	case strings.Contains(path, "/actions/runs?"):
		total := f.total
		if total == 0 {
			total = len(f.runs)
		}
		body = map[string]any{"total_count": total, "workflow_runs": f.runs}
	default:
		return fmt.Errorf("unexpected %s", path)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func fsRun(id int64, title string, created time.Time, status, conclusion string) ghRun {
	return ghRun{ID: id, Path: fixRunWorkflow, Event: "issue_comment", Status: status, Conclusion: conclusion,
		Title: title, URL: fmt.Sprintf("https://github.com/acme/app/actions/runs/%d", id), Created: created}
}

func fixJobs(status, conclusion string, done time.Time) []ghJob {
	j := ghJob{Name: "dispatch / Fix", Status: status, Conclusion: conclusion}
	if status == "completed" {
		j.Completed = &done
	}
	return []ghJob{
		{Name: "dispatch / Route", Status: "completed", Conclusion: "success", Completed: &done},
		{Name: "dispatch / Review", Status: "completed", Conclusion: "skipped", Completed: &done},
		j,
	}
}

// A post's fix run is found by workflow, title and time, and read from
// its Fix job; when the runs can't be told apart, it's left unknown.
func TestReadFixRun(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	at := now.Add(-20 * time.Minute)
	ended := at.Add(8 * time.Minute)
	it := coderPR(nil)
	other := fsRun(9, "something else", at.Add(time.Minute), "completed", "success")
	reply := fsRun(8, it.Title, at.Add(30*time.Second), "completed", "skipped") // a comment that isn't a command
	cases := []struct {
		name  string
		runs  []ghRun
		jobs  map[int64][]ghJob
		total int
		now   time.Time
		want  fixRunState
	}{
		{"running", []ghRun{reply, other, fsRun(1, it.Title, at.Add(20*time.Second), "in_progress", "")},
			map[int64][]ghJob{1: fixJobs("in_progress", "", ended)}, 0, now, fixRunLive},
		{"finished", []ghRun{fsRun(1, it.Title, at.Add(20*time.Second), "completed", "success")},
			map[int64][]ghJob{1: fixJobs("completed", "success", ended)}, 0, now, fixRunDone},
		{"failed", []ghRun{fsRun(1, it.Title, at.Add(20*time.Second), "completed", "failure")},
			map[int64][]ghJob{1: fixJobs("completed", "failure", ended)}, 0, now, fixRunFailed},
		{"cancelled", []ghRun{fsRun(1, it.Title, at.Add(20*time.Second), "completed", "cancelled")},
			map[int64][]ghJob{1: fixJobs("completed", "cancelled", ended)}, 0, now, fixRunFailed},
		{"routed elsewhere", []ghRun{fsRun(1, it.Title, at.Add(20*time.Second), "completed", "success")},
			map[int64][]ghJob{1: fixJobs("completed", "skipped", ended)}, 0, now, fixRunNone},
		{"no run", []ghRun{reply, other}, nil, 0, now, fixRunNone},
		{"no run yet", []ghRun{reply}, nil, 0, at.Add(3 * time.Minute), fixRunUnknown},
		{"still routing", []ghRun{fsRun(1, it.Title, at.Add(20*time.Second), "in_progress", "")},
			map[int64][]ghJob{1: {{Name: "dispatch / Route", Status: "in_progress"}}}, 0, now, fixRunUnknown},
		{"two of them", []ghRun{fsRun(1, it.Title, at.Add(20*time.Second), "completed", "success"), fsRun(2, it.Title, at.Add(40*time.Second), "in_progress", "")},
			map[int64][]ghJob{1: fixJobs("completed", "success", ended), 2: fixJobs("in_progress", "", ended)}, 0, now, fixRunUnknown},
		{"too late to be ours", []ghRun{fsRun(1, it.Title, at.Add(fixRunMatch+time.Minute), "completed", "success")},
			map[int64][]ghJob{1: fixJobs("completed", "success", ended)}, 0, now, fixRunNone},
		{"more than a page", []ghRun{reply}, nil, 150, now, fixRunUnknown},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := fullsendDispatcher(t)
			f := &fakeRuns{runs: c.runs, jobs: c.jobs, total: c.total}
			d.ghREST = f.rest
			r, err := d.readFixRun(context.Background(), it, at, c.now)
			if err != nil {
				t.Fatal(err)
			}
			if r.State != c.want {
				t.Fatalf("state = %q, want %q (%+v)", r.State, c.want, r)
			}
			if !strings.Contains(f.paths[0], "repos/acme/app/actions/runs?event=issue_comment") || !strings.Contains(f.paths[0], "created=%3E%3D") {
				t.Errorf("listed %s", f.paths[0])
			}
			if r.State == fixRunDone && (r.URL == "" || !r.Ended.Equal(ended)) {
				t.Errorf("run = %+v", r)
			}
		})
	}
}

// setFixRun records what a post's fix run on acme/app#40 did.
func setFixRun(d *Dispatcher, at time.Time, r fixRun) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fixRunsSeen == nil {
		d.fixRunsSeen = map[string]fixRun{}
	}
	d.fixRunsSeen[fixRunKey("acme/app#40", at)] = r
}

// A rule's /fs-fix follows its fix run rather than fullsendFixWait.
func TestFixStageFollowsRun(t *testing.T) {
	conflict := coderPR(func(it *model.Item) { it.Merge = "⚠️" })
	url := "https://github.com/acme/app/actions/runs/1"
	cases := []struct {
		name string
		age  time.Duration // since the post
		run  fixRun
		kind StageKind
		want string
	}{
		{"running past the wait", 3 * time.Hour, fixRun{State: fixRunLive, URL: url}, StageWait, "fullsend's fix agent is running /fs-fix: " + url},
		{"failed inside the wait", 10 * time.Minute, fixRun{State: fixRunFailed, URL: url}, StageNeedsYou, "fullsend's fix run for /fs-fix failed: " + url},
		{"finished, push not seen yet", 15 * time.Minute, fixRun{State: fixRunDone, URL: url, Ended: time.Now().Add(-time.Minute)}, StageWait, "waiting for its push"},
		{"finished without a push", 30 * time.Minute, fixRun{State: fixRunDone, URL: url, Ended: time.Now().Add(-20 * time.Minute)}, StageNeedsYou, "finished without a push to c0ffee00"},
		{"never ran", 15 * time.Minute, fixRun{State: fixRunNone}, StageNeedsYou, "/fs-fix started no fix run in fullsend"},
		{"unknown: the timer", 10 * time.Minute, fixRun{}, StageWait, "posted /fs-fix 10m0s ago"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := fullsendDispatcher(t)
			at := time.Now().Add(-c.age)
			d.mu.Lock()
			d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: coderHead, At: at})
			d.mu.Unlock()
			setFixRun(d, at, c.run)
			st := d.Stage(conflict, nil)
			if st.Kind != c.kind || !strings.Contains(st.Reason, c.want) {
				t.Fatalf("stage = %+v", st)
			}
		})
	}
}

// The gate's /fs-fix follows its fix run too.
func TestGateFixFollowsRun(t *testing.T) {
	d, _ := gateDispatcher(t)
	it := readyPR()
	read := time.Now().Add(-3 * time.Hour)
	fix := read.Add(time.Minute)
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: coderHead, Started: read.Add(-time.Hour), Read: &read,
		Result: &reviewResult{Verdict: "REQUEST_CHANGES", Event: "REQUEST_CHANGES", Findings: []reviewFinding{{Severity: "high"}}}, Fix: &fix})
	d.mu.Unlock()
	setFixRun(d, fix, fixRun{State: fixRunLive, URL: "u"})
	if st := d.Stage(it, nil); st.Kind != StageWait || !strings.Contains(st.Reason, "fullsend's fix agent is running uf review's /fs-fix: u") {
		t.Fatalf("stage = %+v", st)
	}
}

// A failed fix run is retried on the next sweep, without waiting
// stallAge; one that finished without a push, or never ran, isn't.
func TestStallSweepFixRun(t *testing.T) {
	conflict := coderPR(func(it *model.Item) { it.Merge = "⚠️" })
	at := time.Now().Add(-20 * time.Minute)
	t.Run("failed", func(t *testing.T) {
		d, g := fullsendDispatcher(t)
		d.mu.Lock()
		d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: coderHead, At: at})
		d.mu.Unlock()
		setFixRun(d, at, fixRun{State: fixRunFailed, URL: "u", Ended: at.Add(5 * time.Minute)})
		msgs := d.AutoDispatch(context.Background(), []model.Item{conflict})
		if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto recovered acme/app#40 at rebase, stopped 15m0s ago") {
			t.Fatalf("msgs = %v", msgs)
		}
		if len(g.bodies) != 1 || g.bodies[0] != "/fs-fix fix merge conflicts" {
			t.Fatalf("posted %v", g.bodies)
		}
	})
	for _, r := range []fixRun{{State: fixRunDone, Ended: at.Add(5 * time.Minute)}, {State: fixRunNone}} {
		t.Run(string(r.State), func(t *testing.T) {
			d, g := fullsendDispatcher(t)
			old := time.Now().Add(-fullsendFixWait - stallAge - time.Hour)
			d.mu.Lock()
			d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: coderHead, At: old})
			d.mu.Unlock()
			setFixRun(d, old, r)
			st := d.Stage(conflict, nil)
			if st.Kind != StageNeedsYou || strings.Contains(st.Reason, "auto retr") {
				t.Fatalf("stage = %+v", st)
			}
			d.AutoDispatch(context.Background(), []model.Item{conflict})
			if len(g.bodies) != 0 {
				t.Errorf("posted %v", g.bodies)
			}
		})
	}
}

// AutoDispatch reads the runs of the posts waiting on a PR's head, and
// stops reading one once it's settled.
func TestReadFixRunsSettles(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	it := coderPR(func(it *model.Item) { it.Merge = "⚠️" })
	at := time.Now().Add(-20 * time.Minute)
	d.mu.Lock()
	d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: coderHead, At: at})
	d.mu.Unlock()
	f := &fakeRuns{runs: []ghRun{fsRun(1, it.Title, at.Add(10*time.Second), "in_progress", "")},
		jobs: map[int64][]ghJob{1: fixJobs("in_progress", "", time.Time{})}}
	d.ghREST = f.rest
	d.readFixRuns(context.Background(), []model.Item{it}, time.Now())
	if r := d.fixRunOf("acme/app#40", at); r.State != fixRunLive {
		t.Fatalf("run = %+v", r)
	}
	done := time.Now().Add(-15 * time.Minute)
	f.runs[0].Status, f.runs[0].Conclusion = "completed", "failure"
	f.jobs[1] = fixJobs("completed", "failure", done)
	d.readFixRuns(context.Background(), []model.Item{it}, time.Now())
	if r := d.fixRunOf("acme/app#40", at); r.State != fixRunFailed {
		t.Fatalf("run = %+v", r)
	}
	n := len(f.paths)
	d.readFixRuns(context.Background(), []model.Item{it}, time.Now())
	if len(f.paths) != n {
		t.Errorf("read a settled run again: %v", f.paths[n:])
	}
}

// AutoDispatch reads a waiting post's fix run itself: without the read,
// every run is unknown and the timers decide as if the feature weren't
// there.
func TestAutoDispatch_ReadsFixRuns(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	conflict := coderPR(func(it *model.Item) { it.Merge = "⚠️" })
	at := time.Now().Add(-20 * time.Minute)
	d.mu.Lock()
	d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: coderHead, At: at})
	d.mu.Unlock()
	f := &fakeRuns{runs: []ghRun{fsRun(1, conflict.Title, at.Add(10*time.Second), "in_progress", "")},
		jobs: map[int64][]ghJob{1: fixJobs("in_progress", "", time.Time{})}}
	d.ghREST = f.rest
	d.AutoDispatch(context.Background(), []model.Item{conflict})
	read := false
	for _, p := range f.paths {
		if strings.Contains(p, "repos/acme/app/actions/runs?event=issue_comment") {
			read = true
		}
	}
	if !read {
		t.Fatalf("AutoDispatch listed no fix runs: %v", f.paths)
	}
	if r := d.fixRunOf("acme/app#40", at); r.State != fixRunLive {
		t.Fatalf("run = %+v, want live", r)
	}
	if st := d.Stage(conflict, nil); st.Kind != StageWait || !strings.Contains(st.Reason, "fullsend's fix agent is running") {
		t.Fatalf("stage = %+v", st)
	}
}

func TestRepoPath_EscapesEachSegment(t *testing.T) {
	cases := []struct{ repo, want string }{
		{"acme/app", "acme/app"},
		{"acme/my.app-2_x", "acme/my.app-2_x"},
		{"acme/a?b", "acme/a%3Fb"},
		{"acme/a#b", "acme/a%23b"},
		{"acme/a/b", "acme/a%2Fb"},
		{"no-slash", "no-slash"},
	}
	for _, tc := range cases {
		if got := repoPath(tc.repo); got != tc.want {
			t.Errorf("repoPath(%q) = %q, want %q", tc.repo, got, tc.want)
		}
	}
}
