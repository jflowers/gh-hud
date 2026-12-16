package dispatch

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// sweepNow lets the next AutoDispatch pass sweep.
func sweepNow(d *Dispatcher) {
	d.mu.Lock()
	d.stallSwept = time.Time{}
	d.mu.Unlock()
}

// A /fs-fix that left the head where it was is posted again once the PR
// has sat at "needs you" for stallAge; a second stop on the head is yours.
func TestStallSweepFixRetry(t *testing.T) {
	d, g := fullsendDispatcher(t)
	conflict := coderPR(func(it *model.Item) { it.Merge = "⚠️" })
	d.mu.Lock()
	d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: coderHead, At: time.Now().Add(-2 * time.Hour)})
	d.mu.Unlock()
	// Stopped, but not for long: the stage says when, and nothing posts.
	st := d.Stage(conflict, nil)
	if st.Kind != StageNeedsYou || !strings.Contains(st.Reason, "; auto retries it once at ") {
		t.Fatalf("stage = %+v", st)
	}
	if msgs := d.AutoDispatch(context.Background(), []model.Item{conflict}); len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto stopped") || len(g.bodies) != 0 {
		t.Fatalf("too soon: %v, posted %v", msgs, g.bodies)
	}
	// Past stallAge: posted again.
	d.mu.Lock()
	d.fixes[0].At = time.Now().Add(-fullsendFixWait - stallAge - time.Minute)
	d.mu.Unlock()
	sweepNow(d)
	msgs := d.AutoDispatch(context.Background(), []model.Item{conflict})
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto recovered acme/app#40 at rebase, stopped 6h0m0s ago") || !strings.HasSuffix(msgs[0], "posted /fs-fix again") {
		t.Fatalf("msgs = %v", msgs)
	}
	if len(g.bodies) != 1 || g.bodies[0] != "/fs-fix fix merge conflicts" {
		t.Fatalf("posted %v", g.bodies)
	}
	if st := d.Stage(conflict, nil); st.Kind != StageWait {
		t.Errorf("after the retry: %+v", st)
	}
	// The retry left the head too: yours, and the stage says it was retried.
	d.mu.Lock()
	d.fixes[1].At = time.Now().Add(-fullsendFixWait - stallAge - time.Minute)
	d.mu.Unlock()
	sweepNow(d)
	d.AutoDispatch(context.Background(), []model.Item{conflict})
	if len(g.bodies) != 1 {
		t.Errorf("retried twice: %v", g.bodies)
	}
	if st := d.Stage(conflict, nil); st.Kind != StageNeedsYou || !strings.Contains(st.Reason, "; auto retried it once at ") || !strings.Contains(st.Reason, "(posted /fs-fix again)") {
		t.Errorf("after two stops: %+v", st)
	}
	// A new head is a new stall.
	if _, ok := d.recoveredOn("acme/app#40", stall{Kind: stallFix, Task: TaskRebase, Key: "beef"}); ok {
		t.Error("a new head counts as retried")
	}
}

// The sweep leaves the stops that are decisions alone.
func TestStallSweepLeavesDecisions(t *testing.T) {
	old := time.Now().Add(-fullsendFixWait - stallAge - time.Hour)
	cases := []struct {
		name  string
		setup func(d *Dispatcher)
	}{
		{"out of /fs-fix rounds", func(d *Dispatcher) {
			for _, h := range []string{"a", "b", coderHead} {
				d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: h, At: old})
			}
		}},
		{"fix runs spent", func(d *Dispatcher) {
			d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: coderHead, At: old})
			d.fixCounts = map[string]fixRuns{"acme/app#40": {Head: coderHead, Done: fixHumanCap}}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, g := fullsendDispatcher(t)
			it := coderPR(func(it *model.Item) { it.Merge = "⚠️" })
			d.mu.Lock()
			c.setup(d)
			d.mu.Unlock()
			st := d.Stage(it, nil)
			if st.Kind != StageNeedsYou || strings.Contains(st.Reason, "auto retr") {
				t.Fatalf("stage = %+v", st)
			}
			d.AutoDispatch(context.Background(), []model.Item{it})
			if len(g.bodies) != 0 {
				t.Errorf("posted %v", g.bodies)
			}
		})
	}
}

// A gate review that left no verdict, where my approval stands on the
// head: the gate is passed, and nothing runs.
func TestStallSweepGateStanding(t *testing.T) {
	d, g := gateDispatcher(t)
	it := readyPR()
	read := time.Now().Add(-stallAge - time.Minute)
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: coderHead, Started: read.Add(-time.Hour), Read: &read, Err: `the review posted nothing (verdict "APPROVE")`})
	d.mu.Unlock()
	d.ghQuery = func(_ context.Context, q string, out any) error {
		return json.Unmarshal([]byte(standingAnswer(coderHead, "me", coderHead, "APPROVED")), out)
	}
	if d.gatePassed(it) {
		t.Fatal("passed before the sweep")
	}
	msgs := d.AutoDispatch(context.Background(), []model.Item{it})
	if len(msgs) != 1 || !strings.Contains(msgs[0], "auto recovered acme/app#40 at review") || !strings.Contains(msgs[0], "your approval stands on c0ffee00") {
		t.Fatalf("msgs = %v", msgs)
	}
	if !d.gatePassed(it) {
		t.Errorf("gate = %+v", d.gateReviewsOn("acme/app#40"))
	}
	if len(g.bodies) != 0 {
		t.Errorf("posted %v", g.bodies)
	}
}

// A gate review that left no verdict, with no approval standing: the
// review runs again, once. Here no machine takes it, so the retry fails,
// says so, and isn't made again.
func TestStallSweepGateRerun(t *testing.T) {
	d, _ := gateDispatcher(t)
	it := readyPR()
	read := time.Now().Add(-stallAge - time.Minute)
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: coderHead, Started: read.Add(-time.Hour), Read: &read, Err: "the review run failed: exit 1"})
	d.mu.Unlock()
	d.ghQuery = func(_ context.Context, q string, out any) error {
		return json.Unmarshal([]byte(standingAnswer(coderHead, "me", "old", "APPROVED")), out)
	}
	msgs := d.AutoDispatch(context.Background(), []model.Item{it})
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto couldn't recover acme/app#40 at review") {
		t.Fatalf("msgs = %v", msgs)
	}
	if gs := d.gateReviewsOn("acme/app#40"); len(gs) != 1 || gs[0].Err == "" {
		t.Errorf("gate = %+v", gs)
	}
	sweepNow(d)
	// The next pass tells you it's yours now, and tries nothing.
	if msgs := d.AutoDispatch(context.Background(), []model.Item{it}); len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto stopped on acme/app#40") || !strings.Contains(msgs[0], "auto retried it once") {
		t.Errorf("tried again: %v", msgs)
	}
	if st := d.Stage(it, nil); !strings.Contains(st.Reason, "; auto retried it once at ") || !strings.Contains(st.Reason, "it failed: ") {
		t.Errorf("stage = %+v", st)
	}
}

// The gate's fix stall carries the gate's round cap: at gateRounds
// non-advisory /fs-fix posts the sweep leaves the PR to you, one below it
// retries once without spending a round, and the advisories' round never
// counts.
func TestStallSweepGateFixRounds(t *testing.T) {
	old := time.Now().Add(-fullsendFixWait - stallAge - time.Hour)

	t.Run("at the cap", func(t *testing.T) {
		d, g := gateDispatcher(t)
		it := readyPR()
		for _, h := range []string{"h1", "h2", coderHead} {
			addGate(d, h, "REQUEST_CHANGES", 1, &old, false)
		}
		st := d.Stage(it, nil)
		if st.Kind != StageNeedsYou || !strings.Contains(st.Reason, "fullsend's fix of uf review left the PR at ") || strings.Contains(st.Reason, "auto retr") {
			t.Fatalf("stage = %+v", st)
		}
		d.AutoDispatch(context.Background(), []model.Item{it})
		if len(g.bodies) != 0 {
			t.Errorf("posted %v", g.bodies)
		}
	})

	t.Run("one below the cap", func(t *testing.T) {
		d, g := gateDispatcher(t)
		it := readyPR()
		addGate(d, "h1", "REQUEST_CHANGES", 1, &old, false)
		addGate(d, coderHead, "REQUEST_CHANGES", 2, &old, false)
		if rounds := gateRoundsSpent(d.gateReviewsOn("acme/app#40")); rounds != 2 {
			t.Fatalf("rounds = %d", rounds)
		}
		st := d.Stage(it, nil)
		if st.Kind != StageNeedsYou || !strings.Contains(st.Reason, "; auto retries it once at ") {
			t.Fatalf("stage = %+v", st)
		}
		msgs := d.AutoDispatch(context.Background(), []model.Item{it})
		if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto recovered acme/app#40 at review") || !strings.HasSuffix(msgs[0], "posted uf review's /fs-fix again") {
			t.Fatalf("msgs = %v", msgs)
		}
		if len(g.bodies) != 1 || !strings.HasPrefix(g.bodies[0], "/fs-fix uf review requested changes") {
			t.Fatalf("posted %v", g.bodies)
		}
		// The retry overwrites the review's fix time; it never adds a round.
		gs := d.gateReviewsOn("acme/app#40")
		if len(gs) != 2 || gateRoundsSpent(gs) != 2 || !gs[1].Fix.After(old) {
			t.Errorf("gate = %+v", gs)
		}
		if st := d.Stage(it, nil); st.Kind != StageWait {
			t.Errorf("after the retry: %+v", st)
		}
		// The retry left the head too: yours, and the stage says it was retried.
		d.mu.Lock()
		for i := range d.gate {
			if d.gate[i].Head == coderHead {
				d.gate[i].Fix = &old
			}
		}
		d.mu.Unlock()
		sweepNow(d)
		d.AutoDispatch(context.Background(), []model.Item{it})
		if len(g.bodies) != 1 {
			t.Errorf("retried twice: %v", g.bodies)
		}
		if st := d.Stage(it, nil); !strings.Contains(st.Reason, "; auto retried it once at ") || !strings.Contains(st.Reason, "(posted uf review's /fs-fix again)") {
			t.Errorf("after two stops: %+v", st)
		}
	})

	t.Run("the advisories' round doesn't count", func(t *testing.T) {
		d, g := gateDispatcher(t)
		it := readyPR()
		for _, h := range []string{"h1", "h2"} {
			addGate(d, h, "REQUEST_CHANGES", 1, &old, false)
		}
		addGate(d, coderHead, "APPROVE", 2, &old, true)
		msgs := d.AutoDispatch(context.Background(), []model.Item{it})
		if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto recovered acme/app#40 at review") {
			t.Fatalf("msgs = %v", msgs)
		}
		if len(g.bodies) != 1 || !strings.HasPrefix(g.bodies[0], "/fs-fix uf review approved with advisories") {
			t.Fatalf("posted %v", g.bodies)
		}
	})
}

// A step's run that failed on an unchanged PR is started again, once. Here
// no machine takes it, so the retry fails, says so, and isn't made again.
func TestStallSweepRunRerun(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{
		"rebase": {Command: "/uf.rebase-pr {num}", Auto: true},
	}
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix // no checkout of acme/r: the retry starts nothing
	it := model.Item{Kind: model.KindPR, Merge: "⚠️", Repo: "acme/r", Num: 7, HeadOID: "abc", UpdatedAt: time.Now().Add(-time.Hour)}
	done := time.Now().Add(-stallAge - time.Hour)
	one := 1
	d.records = []Record{{Task: TaskRebase, Ref: "acme/r#7", StartedAt: done.Add(-time.Hour), FinishedAt: &done, ExitCode: &one, Fingerprint: fingerprint(TaskRebase, it)}}
	runs := recordRuns(d.records)
	st := d.Stage(it, runs)
	if st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, reasonRunFailed) || !strings.Contains(st.Reason, "; auto retries it once at ") {
		t.Fatalf("stage = %+v", st)
	}
	msgs := d.AutoDispatch(context.Background(), []model.Item{it})
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto couldn't recover acme/r#7 at rebase") || !strings.Contains(msgs[0], "(last run failed)") {
		t.Fatalf("msgs = %v", msgs)
	}
	if r, ok := d.recoveredOn("acme/r#7", stall{Kind: stallRun, Task: TaskRebase, Key: fingerprint(TaskRebase, it)}); !ok || r.Err == "" {
		t.Errorf("recovery = %+v, %v", r, ok)
	}
	sweepNow(d)
	// The next pass tells you it's yours now, and tries nothing.
	if msgs := d.AutoDispatch(context.Background(), []model.Item{it}); len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto stopped on acme/r#7") || !strings.Contains(msgs[0], "auto retried it once") {
		t.Errorf("tried again: %v", msgs)
	}
	if st := d.Stage(it, runs); !strings.Contains(st.Reason, "; auto retried it once at ") || !strings.Contains(st.Reason, "it failed: ") {
		t.Errorf("stage = %+v", st)
	}
}

// A step's run that failed or ended unclear on an unchanged PR is a stall;
// one that handed you a question, is still going, or a PR that changed
// since, isn't.
func TestStallOfRun(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	it := model.Item{Kind: model.KindPR, Repo: "acme/web", Num: 7, HeadOID: "abc", UpdatedAt: time.Now().Add(-time.Hour)}
	done := time.Now().Add(-stallAge - time.Hour)
	run := Run{Task: TaskCI, Ref: "acme/web#7", Status: RunFailed, FinishedAt: &done, Fingerprint: fingerprint(TaskCI, it)}
	st := Stage{Kind: StageNeedsYou, Task: TaskCI, Reason: reasonRunFailed}
	s, ok := d.stallOf(it, st, []Run{run})
	if !ok || s.Kind != stallRun || !s.Since.Equal(done) || s.Key != run.Fingerprint {
		t.Fatalf("stall = %+v, %v", s, ok)
	}
	asked := run
	asked.HumanNeeded = true
	if _, ok := d.stallOf(it, st, []Run{asked}); ok {
		t.Error("a question for you is a stall")
	}
	moot := run
	moot.Moot = "the head moved on"
	if _, ok := d.stallOf(it, st, []Run{moot}); ok {
		t.Error("a moot run is a stall")
	}
	older := run
	older.Fingerprint = "older state"
	if _, ok := d.stallOf(it, st, []Run{older}); ok {
		t.Error("a run from an older PR state is a stall")
	}
	live := run
	live.FinishedAt = nil
	if _, ok := d.stallOf(it, st, []Run{live}); ok {
		t.Error("a live run is a stall")
	}
	if _, ok := d.stallOf(it, Stage{Kind: StageNeedsYou, Task: TaskCI, Reason: "last run left work"}, []Run{run}); ok {
		t.Error("left work is a stall")
	}
	if _, ok := d.stallOf(it, Stage{Kind: StageNeedsYou, Task: TaskCI, Reason: "3/3 rounds"}, []Run{run}); ok {
		t.Error("out of rounds is a stall")
	}
}
