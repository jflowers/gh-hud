package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

// reviewPR is a PR of yours with a review thread waiting on you. Its head
// is a commit OID and its waiting component read, so a case opens on it;
// tests that want the stamp to read as unknown change one of those.
func reviewPR() model.Item {
	it := trainPR(1)
	it.Title = "feat: cache the index"
	it.Thread, it.ThreadOpen, it.WaitingOn = 2, 1, "me"
	it.ReviewDecision = "REVIEW_REQUIRED"
	it.UpdatedAt = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	it.HeadOID = strings.Repeat("a", 40)
	it.ReviewReplyStamp = "T1:IC_1"
	return it
}

// fakeThreads answers prThreads' query with these thread nodes, as the
// login "me".
type fakeThreads struct {
	mu      sync.Mutex
	nodes   []map[string]any
	queries int
	posted  []map[string]any
}

func comment(id, login, body string) map[string]any {
	typ := "User"
	if strings.HasSuffix(login, "[bot]") {
		typ = "Bot"
	}
	return map[string]any{"id": id, "url": "https://github.com/acme/r/pull/1#" + id, "body": body,
		"createdAt": "2026-11-20T08:00:00Z", "author": map[string]any{"__typename": typ, "login": login}}
}

func thread(id string, resolved bool, path string, line int, comments ...map[string]any) map[string]any {
	return map[string]any{"id": id, "isResolved": resolved, "isOutdated": false, "path": path, "line": line,
		"opener":   map[string]any{"nodes": comments[:1]},
		"comments": map[string]any{"nodes": comments}}
}

func (f *fakeThreads) query(_ context.Context, q string, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries++
	data, _ := json.Marshal(map[string]any{
		"viewer": map[string]any{"login": "me"},
		"repository": map[string]any{"pullRequest": map[string]any{"title": "feat: cache the index", "url": "https://github.com/acme/r/pull/1",
			"reviewThreads": map[string]any{"nodes": f.nodes}}},
	})
	return json.Unmarshal(data, out)
}

func (f *fakeThreads) mutate(_ context.Context, q string, vars map[string]any, _ any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.Contains(q, "addPullRequestReviewThreadReply") {
		return nil
	}
	f.posted = append(f.posted, vars)
	return nil
}

func (f *fakeThreads) set(nodes ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nodes = nodes
}

func (f *fakeThreads) replies() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.posted...)
}

// waitingThreads: T1 waits on you; the rest don't (answered, resolved,
// opened by a bot).
func waitingThreads() []map[string]any {
	return []map[string]any{
		thread("PRRT_1", false, "index/cache.go", 42, comment("C1", "alice", "Why a map and not an LRU here?")),
		thread("PRRT_2", false, "index/cache.go", 50, comment("C2", "bob", "Typo"), comment("C3", "me", "Fixed.")),
		thread("PRRT_3", true, "README.md", 3, comment("C4", "alice", "nit")),
		thread("PRRT_4", false, "go.mod", 1, comment("C5", "codecov[bot]", "coverage dropped")),
	}
}

func repliesDispatcher(t *testing.T, mode string, f *fakeSupervisor, gh *fakeThreads) *Dispatcher {
	t.Helper()
	d := supervisedDispatcher(t, mode, f)
	d.ghQuery, d.ghMutate = gh.query, gh.mutate
	return d
}

// feedbackStopped records a feedback run on it that changed nothing, so
// its feedback step stops at "needs you".
func feedbackStopped(d *Dispatcher, it model.Item) {
	start, end := time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
	zero := 0
	d.mu.Lock()
	d.records = append(d.records, Record{Task: TaskFeedback, Ref: it.Ref(), Repo: it.Repo, Num: it.Num,
		StartedAt: start, FinishedAt: &end, ExitCode: &zero, Fingerprint: fingerprint(TaskFeedback, it)})
	d.mu.Unlock()
}

func reviewCases(d *Dispatcher) []Case {
	var out []Case
	for _, c := range d.Cases() {
		if c.Kind == CaseReviewReply {
			out = append(out, c)
		}
	}
	return out
}

// A review_reply case opens only once the feedback step leaves the
// threads to you, or when feedback isn't an auto task.
func TestReviewCaseOpensWhenFeedbackStops(t *testing.T) {
	d := repliesDispatcher(t, "propose", &fakeSupervisor{}, &fakeThreads{})
	pr := reviewPR()
	d.updateTrain([]model.Item{pr})
	if cs := reviewCases(d); len(cs) != 0 {
		t.Fatalf("feedback still to run, but a case opened: %+v", cs)
	}
	feedbackStopped(d, pr)
	d.updateTrain([]model.Item{pr})
	cs := reviewCases(d)
	if len(cs) != 1 || cs[0].ID != "review_reply|acme/r|#1" || cs[0].PR != 1 || cs[0].Stamp != strings.Repeat("a", 40)+"|T1:IC_1" {
		t.Fatalf("cases: %+v", cs)
	}
	answered := pr
	answered.ThreadOpen = 0
	d.updateTrain([]model.Item{answered})
	if cs := reviewCases(d); len(cs) != 0 {
		t.Fatalf("nothing waits, but: %+v", cs)
	}

	noFeedback := repliesDispatcher(t, "propose", &fakeSupervisor{}, &fakeThreads{})
	tasks := queueTasks()
	delete(tasks, "feedback")
	noFeedback.opts.Tasks = tasks
	noFeedback.updateTrain([]model.Item{pr})
	if cs := reviewCases(noFeedback); len(cs) != 1 {
		t.Fatalf("no feedback task: %+v", cs)
	}
	off := newTestDispatcher(t, "refuse")
	off.opts.Tasks = tasks
	off.updateTrain([]model.Item{pr})
	if cs := reviewCases(off); len(cs) != 0 {
		t.Fatalf("supervisor off: %+v", cs)
	}
}

// The unknown rule: a waiting PR whose fresh stamp can't be trusted — the
// waiting component didn't read, or the head isn't a commit OID — keeps a
// prior draft's stamp, opens no new case without one, and starts no run.
// A readable stamp opens the case at exactly the head and the waiting
// threads' last comments (re-draft-review-replies-only-when-a-wait,
// FR-001).
func TestReviewCases(t *testing.T) {
	priorStamp := strings.Repeat("b", 40) + "|T1:IC_0"

	t.Run("unread stamp, no prior case", func(t *testing.T) {
		f := &fakeSupervisor{}
		d := repliesDispatcher(t, "propose", f, &fakeThreads{})
		pr := reviewPR()
		pr.ReviewReplyStamp = "" // a waiting thread's identity didn't read
		feedbackStopped(d, pr)
		d.updateTrain([]model.Item{pr})
		if cs := reviewCases(d); len(cs) != 0 {
			t.Fatalf("the stamp is unknown, but a case opened: %+v", cs)
		}
		d.superviseRuns()
		d.mu.Lock()
		running := len(d.supRunning)
		d.mu.Unlock()
		if running != 0 || len(f.calls()) != 0 {
			t.Fatalf("%d runs in flight, %d recorded, all on an unknown stamp", running, len(f.calls()))
		}
	})

	t.Run("unread stamp, prior draft", func(t *testing.T) {
		f := &fakeSupervisor{}
		d := repliesDispatcher(t, "propose", f, &fakeThreads{})
		pr := reviewPR()
		pr.ReviewReplyStamp = ""
		feedbackStopped(d, pr)
		filedDraft(d, priorStamp)
		d.updateTrain([]model.Item{pr})
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].Stamp != priorStamp {
			t.Fatalf("the prior stamp wasn't kept: %+v", cs)
		}
		if cs[0].Proposal == nil || cs[0].Proposal.ID != "prior" {
			t.Fatalf("the prior draft didn't ride the case: %+v", cs)
		}
		d.superviseRuns()
		d.mu.Lock()
		running := len(d.supRunning)
		var kept *Proposal
		for i := range d.proposals {
			if d.proposals[i].Decision.Case == "review_reply|acme/r|#1" {
				kept = &d.proposals[i]
			}
		}
		d.mu.Unlock()
		if running != 0 || kept == nil || kept.ID != "prior" {
			t.Fatalf("the draft didn't hold: %d runs in flight, kept %+v", running, kept)
		}
	})

	t.Run("unread stamp, two prior drafts keep the newest", func(t *testing.T) {
		// priorReviewStampLocked scans the proposals backward, so the
		// newest filed stamp for the case is the one an unknown refresh
		// keeps — a re-filed draft must never fall back to an older one.
		older := strings.Repeat("b", 40) + "|T1:IC_old"
		newer := strings.Repeat("b", 40) + "|T1:IC_new"
		f := &fakeSupervisor{}
		d := repliesDispatcher(t, "propose", f, &fakeThreads{})
		pr := reviewPR()
		pr.ReviewReplyStamp = ""
		feedbackStopped(d, pr)
		filedDraft(d, older)
		filedDraft(d, newer)
		d.updateTrain([]model.Item{pr})
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].Stamp != newer {
			t.Fatalf("the newest prior stamp wasn't kept: %+v", cs)
		}
		d.superviseRuns()
		d.mu.Lock()
		running := len(d.supRunning)
		d.mu.Unlock()
		if running != 0 || len(f.calls()) != 0 {
			t.Fatalf("%d runs in flight, %d recorded; the newest draft must hold on an unknown stamp", running, len(f.calls()))
		}
	})

	t.Run("head not a commit OID", func(t *testing.T) {
		for _, head := range []string{"abc", "", strings.Repeat("g", 40)} {
			t.Run(fmt.Sprintf("head %q", head), func(t *testing.T) {
				// The waiting component read; the head can't be named,
				// so the stamp is unknown all the same.
				f := &fakeSupervisor{}
				d := repliesDispatcher(t, "propose", f, &fakeThreads{})
				pr := reviewPR()
				pr.HeadOID = head
				feedbackStopped(d, pr)
				d.updateTrain([]model.Item{pr})
				if cs := reviewCases(d); len(cs) != 0 {
					t.Fatalf("a case opened on a head that isn't a commit: %+v", cs)
				}
				d.superviseRuns()
				d.mu.Lock()
				running := len(d.supRunning)
				d.mu.Unlock()
				if running != 0 || len(f.calls()) != 0 {
					t.Fatalf("%d runs in flight, %d recorded, all on an unknown stamp", running, len(f.calls()))
				}

				d2 := repliesDispatcher(t, "propose", &fakeSupervisor{}, &fakeThreads{})
				pr2 := reviewPR()
				pr2.HeadOID = head
				feedbackStopped(d2, pr2)
				filedDraft(d2, priorStamp)
				d2.updateTrain([]model.Item{pr2})
				if cs := reviewCases(d2); len(cs) != 1 || cs[0].Stamp != priorStamp {
					t.Fatalf("the prior stamp wasn't kept: %+v", cs)
				}
			})
		}
	})

	t.Run("readable stamp", func(t *testing.T) {
		d := repliesDispatcher(t, "propose", &fakeSupervisor{}, &fakeThreads{})
		pr := reviewPR() // 40-hex head, waiting component T1:IC_1
		feedbackStopped(d, pr)
		d.updateTrain([]model.Item{pr})
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].ID != "review_reply|acme/r|#1" || cs[0].Stamp != strings.Repeat("a", 40)+"|T1:IC_1" {
			t.Fatalf("cases: %+v", cs)
		}
	})
}

// The stamp a draft holds for is the PR's head and its waiting threads'
// last comments, so a refresh whose only changes are PR activity — a
// label, a check result, a reaction, a comment outside the waiting
// threads — leaves the stamp identical and the pending draft standing
// (re-draft-review-replies-only-when-a-wait, FR-002; the heart of #1031:
// the old stamp's UpdatedAt component was the bug). A reaction and an
// unrelated issue comment never reach the Item beyond UpdatedAt — neither
// touches a waiting thread's last-comment id — so their rows carry the
// bump alone, which is all the model boundary sees of them. The last row
// is the teeth: the same refresh with the head moved does lapse the draft
// and start a new run, so the holds above aren't vacuous.
func TestReviewStamp_IgnoresLabelsAndCI(t *testing.T) {
	head := strings.Repeat("a", 40)
	stamp := head + "|T1:IC_1"
	// bump is what any PR activity does to the Item's stamp inputs beyond
	// its own field: UpdatedAt moves, nothing the stamp reads does.
	later := time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC)
	bump := func(it *model.Item) { it.UpdatedAt = later }

	rows := []struct {
		name    string
		base    func(*model.Item) // the PR state the draft was filed at
		refresh func(*model.Item) // the activity between the two refreshes
	}{
		{
			name: "label added",
			refresh: func(it *model.Item) {
				bump(it)
				it.Labels = append(it.Labels, "needs-review")
			},
		},
		{
			// The CI flip of FR-002's scenario: the coarse CI signal moves
			// pending→failing while every required check passes (only a
			// non-required check failed), so the ci step doesn't take the
			// PR either — the flip reaches the CI field, which the stamp
			// never reads.
			name: "the CI signal flips pending to failing",
			base: func(it *model.Item) { it.CI = model.CIPending; it.ChecksRequired = true },
			refresh: func(it *model.Item) {
				bump(it)
				it.CI = model.CIFail
			},
		},
		{
			// A reaction on the waiting thread's comment is not a comment:
			// the refresh reads nothing of it beyond the UpdatedAt bump.
			name:    "reaction on the waiting thread's comment",
			refresh: bump,
		},
		{
			// A comment outside the waiting threads leaves their
			// last-comment ids alone; the Item carries only the bump.
			name:    "unrelated issue comment",
			refresh: bump,
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f := &fakeSupervisor{}
			d := repliesDispatcher(t, "propose", f, &fakeThreads{})
			pr := reviewPR()
			if row.base != nil {
				row.base(&pr)
			}
			feedbackStopped(d, pr)
			filedDraft(d, stamp)
			d.updateTrain([]model.Item{pr})

			refreshed := pr
			row.refresh(&refreshed)
			// The changed PR runs its feedback step again and stops at
			// "needs you" once more — the state the stamp decides from.
			feedbackStopped(d, refreshed)
			d.updateTrain([]model.Item{refreshed})

			cs := reviewCases(d)
			if len(cs) != 1 || cs[0].Stamp != stamp {
				t.Fatalf("cases = %+v; the draft still holds for %q", cs, stamp)
			}
			if cs[0].Proposal == nil || cs[0].Proposal.ID != "prior" {
				t.Fatalf("the pending draft doesn't ride the case: %+v", cs)
			}
			d.superviseRuns()
			d.mu.Lock()
			running := len(d.supRunning)
			var live *Proposal
			for i := range d.proposals {
				if d.proposals[i].Decision.Case == "review_reply|acme/r|#1" {
					live = &d.proposals[i]
				}
			}
			d.mu.Unlock()
			if running != 0 || len(f.calls()) != 0 {
				t.Fatalf("%d runs in flight, %d recorded; %q must not re-draft", running, len(f.calls()), row.name)
			}
			if live == nil || live.ID != "prior" || live.Status != ProposalPending || live.Decision.Facts.Stamp != stamp {
				t.Fatalf("the pending draft didn't survive the refresh: %+v", live)
			}
		})
	}

	t.Run("a head move lapses the draft", func(t *testing.T) {
		// The gate parks the re-draft's agent run until the assertions are
		// made, so "a run started" is observed, not raced; filed hands the
		// run's filing to the test, so the wait after the gate is a
		// receive (gatedDraft), not a poll.
		gate := make(chan struct{})
		f := &fakeSupervisor{gate: gate, filed: make(chan struct{})}
		gh := &fakeThreads{}
		gh.set(waitingThreads()...)
		d := repliesDispatcher(t, "propose", f, gh)
		pr := reviewPR()
		feedbackStopped(d, pr)
		filedDraft(d, stamp)
		d.updateTrain([]model.Item{pr})

		pushed := pr
		pushed.HeadOID = strings.Repeat("c", 40)
		bump(&pushed)
		feedbackStopped(d, pushed)
		d.updateTrain([]model.Item{pushed})

		moved := strings.Repeat("c", 40) + "|T1:IC_1"
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].Stamp != moved {
			t.Fatalf("cases = %+v; the moved head must stamp %q", cs, moved)
		}
		d.superviseRuns()
		d.mu.Lock()
		running := len(d.supRunning)
		var kept *Proposal
		for i := range d.proposals {
			if d.proposals[i].Decision.Case == "review_reply|acme/r|#1" {
				kept = &d.proposals[i]
			}
		}
		d.mu.Unlock()
		if kept != nil {
			t.Fatalf("the head moved, but the draft held: %+v", kept)
		}
		if running != 1 {
			t.Fatalf("%d runs in flight; the moved head must start a new draft run", running)
		}
		close(gate)
		if p := gatedDraft(t, f, d, "review_reply|acme/r|#1"); p.ID == "prior" || p.Decision.Facts.Stamp != moved {
			t.Fatalf("the re-draft didn't take over the case: %+v", p)
		}
	})
}

// filedDraft records a pending draft on the review case at stamp, as a
// supervisor run that already finished would have.
func filedDraft(d *Dispatcher, stamp string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.proposals = append(d.proposals, Proposal{ID: "prior", Status: ProposalPending,
		Decision: Decision{Case: "review_reply|acme/r|#1", Kind: DecideAnswer,
			Facts: CaseFacts{PRs: []int{1}, Stamp: stamp}}})
}

// pendingDraft waits for the supervisor's draft on the case.
func pendingDraft(t *testing.T, d *Dispatcher, id string) Proposal {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		running := d.supRunning[id]
		var p *Proposal
		for i := range d.proposals {
			if d.proposals[i].Decision.Case == id {
				p = &d.proposals[i]
			}
		}
		var out Proposal
		if p != nil {
			out = *p
		}
		d.mu.Unlock()
		if !running && p != nil {
			return out
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no draft")
	return Proposal{}
}

// draftState is a consistent snapshot of the supervisor's state on one
// review case: how many runs are in flight across the dispatcher, and the
// proposal riding the case, copied out under the lock, if any.
func draftState(d *Dispatcher, id string) (int, Proposal, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	running := len(d.supRunning)
	var kept Proposal
	var ok bool
	for i := range d.proposals {
		if d.proposals[i].Decision.Case == id {
			kept, ok = d.proposals[i], true
		}
	}
	return running, kept, ok
}

// gatedDraft waits for the gated run's filing and returns the case's
// proposal then — pendingDraft's wait and assertions on the fake's filed
// channel instead of a poll. The run goroutine signals the channel
// (reviewFiled) with the dispatcher's lock held, so the receive is the
// wait and the store read below happens only once the filing is unlocked
// and visible; the deadline only turns a lost signal into a named
// failure instead of a hang.
func gatedDraft(t *testing.T, f *fakeSupervisor, d *Dispatcher, id string) Proposal {
	t.Helper()
	select {
	case <-f.filed:
	case <-time.After(5 * time.Second):
		t.Fatal("the gated run never filed its draft")
		return Proposal{}
	}
	running, p, ok := draftState(d, id)
	if running != 0 || !ok {
		t.Fatalf("case %s: no filed draft rides it, %d runs in flight", id, running)
	}
	return p
}

// draftedWaitingCase opens the review_reply case on reviewPR — a PR of
// yours whose T1 waits on you at a×40|T1:IC_1 — with a pending draft
// already filed for that stamp, as a finished supervisor run would have
// left it. f answers (and gates) the re-draft runs the subtest starts.
func draftedWaitingCase(t *testing.T, f *fakeSupervisor) (*Dispatcher, model.Item) {
	t.Helper()
	gh := &fakeThreads{}
	gh.set(waitingThreads()...)
	d := repliesDispatcher(t, "propose", f, gh)
	pr := reviewPR()
	feedbackStopped(d, pr)
	filedDraft(d, reviewStamp(pr))
	d.updateTrain([]model.Item{pr})
	cs := reviewCases(d)
	if len(cs) != 1 || cs[0].Stamp != reviewStamp(pr) || cs[0].Proposal == nil || cs[0].Proposal.ID != "prior" {
		t.Fatalf("setup: the case must open at %q with the pending draft riding it: %+v", reviewStamp(pr), cs)
	}
	return d, pr
}

// The lapse matrix (re-draft-review-replies-only-when-a-wait, FR-003 and
// FR-004): a draft holds for the PR's head and the last comments of the
// threads waiting on you, so a head move, a new comment on a waiting
// thread, or a new thread that waits changes the stamp, drops the pending
// draft and starts exactly one re-draft run — the gate parks each
// re-draft's agent run while the drop and the run count are read, so
// nothing is raced. The owner's own reply leaves nothing waiting: the case
// closes, the draft is dropped and no run starts. The head-move row in
// TestReviewStamp_IgnoresLabelsAndCI gives that test's holds their teeth;
// these rows stand on their own, each from fresh state.
func TestReviewStamp_LapsesOnHeadOrWaitingChange(t *testing.T) {
	head := strings.Repeat("a", 40)
	stamp := head + "|T1:IC_1"
	caseID := "review_reply|acme/r|#1"
	later := time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC)

	t.Run("a head move changes the stamp and lapses the draft", func(t *testing.T) {
		gate := make(chan struct{})
		f := &fakeSupervisor{gate: gate, filed: make(chan struct{})}
		d, pr := draftedWaitingCase(t, f)

		pushed := pr
		pushed.HeadOID = strings.Repeat("b", 40)
		pushed.UpdatedAt = later // a push moves the PR's time too; the stamp must not need it
		feedbackStopped(d, pushed)
		d.updateTrain([]model.Item{pushed})

		moved := strings.Repeat("b", 40) + "|T1:IC_1"
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].Stamp != moved {
			t.Fatalf("cases = %+v; the moved head must stamp %q", cs, moved)
		}
		d.superviseRuns()
		running, kept, ok := draftState(d, caseID)
		if ok {
			t.Fatalf("the head moved, but the draft held: %+v", kept)
		}
		if running != 1 {
			t.Fatalf("%d runs in flight; the moved head must start one new draft run", running)
		}
		close(gate)
		if p := gatedDraft(t, f, d, caseID); p.ID == "prior" || p.Decision.Facts.Stamp != moved {
			t.Fatalf("the re-draft didn't take over the case at the moved stamp: %+v", p)
		}
	})

	t.Run("a new comment on the waiting thread changes the stamp and lapses the draft", func(t *testing.T) {
		gate := make(chan struct{})
		f := &fakeSupervisor{gate: gate, filed: make(chan struct{})}
		d, pr := draftedWaitingCase(t, f)

		replied := pr
		replied.ReviewReplyStamp = "T1:IC_2" // the reviewer's answer is T1's last comment now
		replied.UpdatedAt = later            // and the comment moved the PR's time
		feedbackStopped(d, replied)
		d.updateTrain([]model.Item{replied})

		newStamp := head + "|T1:IC_2"
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].Stamp != newStamp {
			t.Fatalf("cases = %+v; the new comment must stamp %q", cs, newStamp)
		}
		d.superviseRuns()
		running, kept, ok := draftState(d, caseID)
		if ok {
			t.Fatalf("the waiting thread got a new comment, but the draft held: %+v", kept)
		}
		if running != 1 {
			t.Fatalf("%d runs in flight; the new comment must start one new draft run", running)
		}
		close(gate)
		if p := gatedDraft(t, f, d, caseID); p.ID == "prior" || p.Decision.Facts.Stamp != newStamp {
			t.Fatalf("the re-draft didn't take over the case at the new comment's stamp: %+v", p)
		}
	})

	t.Run("the owner's reply closes the case", func(t *testing.T) {
		f := &fakeSupervisor{}
		d, pr := draftedWaitingCase(t, f)

		answered := pr
		answered.ThreadOpen = 0        // the owner's reply made T1's last comment theirs
		answered.ReviewReplyStamp = "" // so the waiting component lost its only pair
		answered.UpdatedAt = later
		feedbackStopped(d, answered)
		d.updateTrain([]model.Item{answered})
		if cs := reviewCases(d); len(cs) != 0 {
			t.Fatalf("nothing waits on you, but: %+v", cs)
		}
		d.superviseRuns()
		running, kept, ok := draftState(d, caseID)
		if ok {
			t.Fatalf("the case closed, but the draft held: %+v", kept)
		}
		if running != 0 || len(f.calls()) != 0 {
			t.Fatalf("%d runs in flight, %d recorded; a closed case starts no run", running, len(f.calls()))
		}
	})

	t.Run("a new waiting thread grows the stamp and lapses the draft", func(t *testing.T) {
		gate := make(chan struct{})
		f := &fakeSupervisor{gate: gate, filed: make(chan struct{})}
		d, pr := draftedWaitingCase(t, f)

		grown := pr
		grown.Thread, grown.ThreadOpen = 3, 2 // a reviewer opened T2: unresolved, human, not answered
		grown.ReviewReplyStamp = "T1:IC_1|T2:IC_9"
		grown.UpdatedAt = later
		feedbackStopped(d, grown)
		d.updateTrain([]model.Item{grown})

		grownStamp := head + "|T1:IC_1|T2:IC_9" // pairs sorted by thread id, as BuildPRItem joins them
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].Stamp != grownStamp {
			t.Fatalf("cases = %+v; the new waiting thread must stamp %q", cs, grownStamp)
		}
		d.superviseRuns()
		running, kept, ok := draftState(d, caseID)
		if ok {
			t.Fatalf("a new thread waits, but the draft held: %+v", kept)
		}
		if running != 1 {
			t.Fatalf("%d runs in flight; the new waiting thread must start one new draft run", running)
		}
		close(gate)
		if p := gatedDraft(t, f, d, caseID); p.ID == "prior" || p.Decision.Facts.Stamp != grownStamp {
			t.Fatalf("the re-draft didn't take over the case at the grown stamp: %+v", p)
		}
	})

	t.Run("a force-push back to the old head re-drafts at the earlier stamp", func(t *testing.T) {
		gate := make(chan struct{})
		f := &fakeSupervisor{gate: gate, filed: make(chan struct{}), answers: [][]byte{
			answer(map[string]any{"summary": "Answered at the pushed head.",
				"replies": []map[string]any{{"thread": "T1", "body": "The index is rebuilt per run."}}}),
			answer(map[string]any{"summary": "Answered back at the old head.",
				"replies": []map[string]any{{"thread": "T1", "body": "Still rebuilt per run."}}}),
		}}
		d, pr := draftedWaitingCase(t, f)

		pushed := pr
		pushed.HeadOID = strings.Repeat("b", 40)
		pushed.UpdatedAt = later
		feedbackStopped(d, pushed)
		d.updateTrain([]model.Item{pushed})
		moved := strings.Repeat("b", 40) + "|T1:IC_1"
		d.superviseRuns()
		if running, _, ok := draftState(d, caseID); ok || running != 1 {
			t.Fatalf("the moved head must drop the draft (held %t) and start one run (%d in flight)", ok, running)
		}
		close(gate)
		if p := gatedDraft(t, f, d, caseID); p.Decision.Facts.Stamp != moved {
			t.Fatalf("the re-draft at the pushed head: %+v", p)
		}

		back := pr // force-pushed to the old head, same waiting T1:IC_1
		back.UpdatedAt = time.Date(2026, 11, 27, 11, 15, 0, 0, time.UTC)
		feedbackStopped(d, back)
		d.updateTrain([]model.Item{back})
		cs := reviewCases(d)
		if len(cs) != 1 || cs[0].Stamp != stamp {
			t.Fatalf("cases = %+v; the returned head must stamp the earlier %q", cs, stamp)
		}
		d.superviseRuns()
		if _, kept, ok := draftState(d, caseID); ok && kept.Decision.Facts.Stamp == moved {
			t.Fatalf("the head came back, but the pushed-head draft held: %+v", kept)
		}
		p := gatedDraft(t, f, d, caseID)
		if p.Decision.Facts.Stamp != stamp {
			t.Fatalf("the re-draft didn't take over the case at the earlier stamp: %+v", p)
		}
		if calls, left := len(f.calls()), f.answersLeft(); calls != 2 || left != 0 {
			t.Fatalf("%d runs recorded, %d answers left; two lapses must start exactly two runs", calls, left)
		}
	})
}

// A failed thread read fails closed (FR-005,
// re-draft-review-replies-only-when-a-wait): a PR whose case was healthy —
// open at a×40|T1:IC_1 with a pending draft riding — fails its thread read
// on the next refresh, and the case keeps exactly the prior stamp, the
// draft still rides it, and no new run starts. The failure is modeled at
// the Item boundary the way the code propagates it: the readThreadComments
// batch came back without the waiting thread's last comment, which is what
// BuildPRItem sees — the thread still counts in ThreadOpen but contributes
// no pair, so the component reads unknown (empty with ThreadOpen > 0; the
// model's own semantics are TestReviewReplyStamp's, internal/model). The
// head read fine; only the comments didn't. Surfacing that gap is #998's
// scope; this change only fails closed. A failed read on a PR with no
// prior case opens no case and starts no run — that half is TestReviewCases'
// "unread stamp, no prior case" subtest.
func TestReviewStamp_ThreadReadErrorFailsClosed(t *testing.T) {
	head := strings.Repeat("a", 40)
	stamp := head + "|T1:IC_1"
	caseID := "review_reply|acme/r|#1"

	f := &fakeSupervisor{}
	d, pr := draftedWaitingCase(t, f) // the case is open at stamp, draft "prior" riding

	// The next refresh reads the PR itself fine — the head didn't move,
	// its activity moved UpdatedAt — but its thread-comment batch failed,
	// so the waiting thread's Last data is missing and BuildPRItem stamps
	// no pair for it: ThreadOpen still counts it, the component is empty.
	// The changed PR runs its feedback step again and stops at "needs you"
	// once more — the state the stamp decides from.
	unread := pr
	unread.ReviewReplyStamp = "" // the waiting thread's last comment didn't read
	unread.UpdatedAt = time.Date(2026, 11, 27, 10, 30, 0, 0, time.UTC)
	feedbackStopped(d, unread)
	d.updateTrain([]model.Item{unread})

	cs := reviewCases(d)
	if len(cs) != 1 || cs[0].Stamp != stamp {
		t.Fatalf("cases = %+v; the failed read must keep the prior stamp %q", cs, stamp)
	}
	if cs[0].Proposal == nil || cs[0].Proposal.ID != "prior" {
		t.Fatalf("the pending draft doesn't ride the case: %+v", cs)
	}

	d.superviseRuns()
	running, kept, ok := draftState(d, caseID)
	if running != 0 || len(f.calls()) != 0 {
		t.Fatalf("%d runs in flight, %d recorded; a failed thread read must start no draft run", running, len(f.calls()))
	}
	if !ok || kept.ID != "prior" || kept.Status != ProposalPending || kept.Decision.Facts.Stamp != stamp {
		t.Fatalf("the pending draft didn't hold through the failed read: %+v", kept)
	}
}

// The D4 migration (re-draft-review-replies-only-when-a-wait, design.md):
// a draft filed before the upgrade holds the old
// HeadOID|UpdatedAt|ThreadOpen stamp its proposal persisted, and the
// upgraded code computes HeadOID|waiting instead. On the first refresh
// after upgrade the persisted stamp can't equal the fresh one — the
// format changed under it — so the draft lapses by FR-003's semantics
// and re-drafts exactly once, the fresh proposal carrying the
// new-format stamp; the second refresh at the same state finds that
// stamp already persisted and holds, so the one-time burst ends there.
// In production the burst is bounded by supervisorMaxRunning (one case
// at a time); here the gated fakeSupervisor parks the one re-draft so
// the lapse is observed, not raced.
func TestReviewStampMigration(t *testing.T) {
	head := strings.Repeat("a", 40)
	// fresh is what the upgraded reviewStamp computes for this PR;
	// oldStamp is what the pre-upgrade hub persisted for the same PR —
	// HeadOID|UpdatedAt.Unix()|ThreadOpen, D4's format. It is filed
	// straight into the proposal rather than computed: reviewStamp now
	// emits the new format, so no code path produces this string
	// anymore. That is the point — the persisted artifact predates the
	// upgrade.
	fresh := head + "|T1:IC_1"
	oldStamp := head + "|1795775400|1"
	caseID := "review_reply|acme/r|#1"

	gate := make(chan struct{})
	f := &fakeSupervisor{gate: gate, filed: make(chan struct{}), answers: [][]byte{answer(map[string]any{
		"summary": "Answered the LRU question.",
		"replies": []map[string]any{{"thread": "T1", "body": "The index is rebuilt per run."}},
	})}}
	gh := &fakeThreads{}
	gh.set(waitingThreads()...)
	d := repliesDispatcher(t, "propose", f, gh)
	pr := reviewPR() // head a×40, waiting T1:IC_1: the state both refreshes see
	feedbackStopped(d, pr)
	filedDraft(d, oldStamp)

	// First refresh after upgrade: the fresh stamp is readable, so the
	// case names the new-format state, not the old stamp the draft holds.
	d.updateTrain([]model.Item{pr})
	cs := reviewCases(d)
	if len(cs) != 1 || cs[0].Stamp != fresh {
		t.Fatalf("cases = %+v; the first refresh after upgrade must stamp the fresh %q", cs, fresh)
	}
	d.superviseRuns()
	running, kept, ok := draftState(d, caseID)
	if ok {
		t.Fatalf("the old-format stamp must lapse the draft, but it held: %+v", kept)
	}
	if running != 1 {
		t.Fatalf("%d runs in flight; the migration burst is one re-draft run, no more", running)
	}
	close(gate)
	p := gatedDraft(t, f, d, caseID)
	if p.ID == "prior" || p.Status != ProposalPending || p.Decision.Facts.Stamp != fresh {
		t.Fatalf("the re-draft didn't take over the case at the new-format stamp: %+v", p)
	}
	if calls := len(f.calls()); calls != 1 {
		t.Fatalf("%d runs recorded; the migration re-drafts exactly once", calls)
	}

	// Second refresh at the same state: the persisted stamp is the fresh
	// one now, so the re-drafted proposal holds and no further run starts.
	d.updateTrain([]model.Item{pr})
	if cs := reviewCases(d); len(cs) != 1 || cs[0].Stamp != fresh || cs[0].Proposal == nil || cs[0].Proposal.ID != p.ID {
		t.Fatalf("cases = %+v; the second refresh must keep the case at %q with the re-draft riding", cs, fresh)
	}
	d.superviseRuns()
	running, kept, ok = draftState(d, caseID)
	if running != 0 || len(f.calls()) != 1 {
		t.Fatalf("%d runs in flight, %d recorded; a second refresh at the same state must not re-draft again", running, len(f.calls()))
	}
	if !ok || kept.ID == "prior" || kept.Status != ProposalPending || kept.Decision.Facts.Stamp != fresh {
		t.Fatalf("the re-drafted proposal didn't survive the second refresh: %+v", kept)
	}
}

// The supervisor drafts a reply to the thread waiting on you, it waits for
// you even in act mode, and approving posts it to that thread (#180).
func TestDraftedRepliesWaitForYouThenPost(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{answer(map[string]any{
		"summary": "Answered the LRU question.",
		"replies": []map[string]any{{"thread": "T1", "body": "The index is rebuilt per run, so it never outgrows memory; an LRU would only add eviction cost."}},
	})}}
	gh := &fakeThreads{}
	gh.set(waitingThreads()...)
	d := repliesDispatcher(t, "act", f, gh)
	pr := reviewPR()
	feedbackStopped(d, pr)
	d.updateTrain([]model.Item{pr})
	d.superviseRuns()
	p := pendingDraft(t, d, "review_reply|acme/r|#1")
	if p.Status != ProposalPending || len(p.Decision.Replies) != 1 {
		t.Fatalf("draft: %+v", p)
	}
	r := p.Decision.Replies[0]
	if r.Thread != "PRRT_1" || r.LastComment != "C1" || r.Author != "alice" || r.Path != "index/cache.go" || r.Line != 42 || !strings.Contains(r.Body, "rebuilt per run") {
		t.Fatalf("reply: %+v", r)
	}
	brief := f.calls()[0].Prompt
	if !strings.Contains(brief, "## T1: index/cache.go:42") || !strings.Contains(brief, "Why a map and not an LRU") ||
		strings.Contains(brief, "Typo") || strings.Contains(brief, "coverage dropped") || strings.Contains(brief, "nit") {
		t.Fatalf("brief:\n%s", brief)
	}
	if len(gh.replies()) != 0 {
		t.Fatal("posted before approval")
	}
	if st := d.Stage(pr, recordRuns(d.records)); st.Kind != StageNeedsYou || st.Reason != "approve 1 drafted reply?" {
		t.Fatalf("stage: %+v", st)
	}
	cs := reviewCases(d)
	if len(cs) != 1 || cs[0].Proposal == nil || cs[0].Proposal.ID != p.ID || cs[0].Note != "" {
		t.Fatalf("case: %+v", cs)
	}

	if err := d.Approve(p.ID); err != nil {
		t.Fatal(err)
	}
	posted := gh.replies()
	if len(posted) != 1 || posted[0]["id"] != "PRRT_1" || posted[0]["body"] != r.Body {
		t.Fatalf("posted: %+v", posted)
	}
	got := pendingDraft(t, d, "review_reply|acme/r|#1")
	if got.Status != ProposalApproved || got.Note != "posted 1 reply on acme/r#1" {
		t.Fatalf("after approve: %+v", got)
	}
	if cs := reviewCases(d); len(cs) != 1 || cs[0].Note != got.Note {
		t.Fatalf("the case doesn't say what was posted: %+v", cs)
	}
	// Held off: no new draft for the same PR state.
	d.superviseRuns()
	time.Sleep(20 * time.Millisecond)
	if n := len(f.calls()); n != 1 {
		t.Fatalf("drafted again: %d", n)
	}
}

// A thread that moved after the draft gets nothing posted.
func TestApproveSkipsMovedThreads(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{answer(map[string]any{
		"summary": "One reply.",
		"replies": []map[string]any{{"thread": "T1", "body": "Because the index is per run."}},
	})}}
	gh := &fakeThreads{}
	gh.set(waitingThreads()...)
	d := repliesDispatcher(t, "propose", f, gh)
	pr := reviewPR()
	feedbackStopped(d, pr)
	d.updateTrain([]model.Item{pr})
	d.superviseRuns()
	p := pendingDraft(t, d, "review_reply|acme/r|#1")

	gh.set(thread("PRRT_1", false, "index/cache.go", 42, comment("C1", "alice", "Why a map?"), comment("C9", "alice", "Never mind, saw the comment.")))
	err := d.Approve(p.ID)
	if err == nil || !strings.Contains(err.Error(), "every thread moved") || len(gh.replies()) != 0 {
		t.Fatalf("approve: %v, posted %v", err, gh.replies())
	}
	if got := pendingDraft(t, d, p.Decision.Case); got.Status != ProposalRefused {
		t.Fatalf("status %s", got.Status)
	}
}

// Rejecting posts nothing; a supervisor that drafts nothing leaves a note
// and the threads wait on you.
func TestRejectAndNothingDrafted(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{answer(map[string]any{
		"summary": "The LRU question needs a code change first; nothing to post.",
		"replies": []map[string]any{},
	})}}
	gh := &fakeThreads{}
	gh.set(waitingThreads()...)
	d := repliesDispatcher(t, "propose", f, gh)
	pr := reviewPR()
	feedbackStopped(d, pr)
	d.updateTrain([]model.Item{pr})
	d.superviseRuns()
	p := pendingDraft(t, d, "review_reply|acme/r|#1")
	if p.Status != ProposalApplied || len(p.Decision.Replies) != 0 || !strings.HasPrefix(p.Decision.Summary, "no replies drafted: The LRU question") {
		t.Fatalf("nothing drafted: %+v", p)
	}
	if st := d.Stage(pr, recordRuns(d.records)); st.Kind != StageNeedsYou || st.Reason != "ran, nothing changed" {
		t.Fatalf("stage: %+v", st)
	}
	if cs := reviewCases(d); len(cs) != 1 || cs[0].Proposal != nil || cs[0].Note != p.Decision.Summary {
		t.Fatalf("the case doesn't say why nothing was drafted: %+v", cs)
	}
	if err := d.Reject(p.ID); err == nil {
		t.Fatal("rejected a note")
	}

	f2 := &fakeSupervisor{answers: [][]byte{answer(map[string]any{
		"summary": "One reply.", "replies": []map[string]any{{"thread": "T1", "body": "Per run."}},
	})}}
	d2 := repliesDispatcher(t, "propose", f2, gh)
	feedbackStopped(d2, pr)
	d2.updateTrain([]model.Item{pr})
	d2.superviseRuns()
	p2 := pendingDraft(t, d2, "review_reply|acme/r|#1")
	if err := d2.Reject(p2.ID); err != nil {
		t.Fatal(err)
	}
	if len(gh.replies()) != 0 {
		t.Fatalf("posted after reject: %v", gh.replies())
	}
	if cs := reviewCases(d2); len(cs) != 1 || cs[0].Proposal != nil || cs[0].Note != "you rejected the supervisor's answer" {
		t.Fatalf("the case doesn't say you rejected it: %+v", cs)
	}
}

func TestDraftAnswerChecks(t *testing.T) {
	threads := []reviewThread{{Label: "T1", ID: "PRRT_1", Comments: []threadComment{{ID: "C1", Author: "alice", Body: "why?"}}}}
	ans := func(js string) draftAnswer {
		var a draftAnswer
		if err := json.Unmarshal([]byte(js), &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	cases := map[string]string{
		`{"summary": "x", "replies": [{"thread": "T2", "body": "hi"}]}`:                                          "isn't one of the threads",
		`{"summary": "x", "replies": [{"thread": "T1", "body": " "}]}`:                                           "is empty",
		`{"summary": "x", "replies": [{"thread": "T1", "body": "a"}, {"thread": "T1", "body": "b"}]}`:            "two replies",
		`{"summary": "", "replies": []}`:                                                                         "summary is empty",
		`{"summary": "x", "replies": [{"thread": "T1", "body": "` + strings.Repeat("a", replyBodyMax+1) + `"}]}`: "keep it under",
	}
	for js, want := range cases {
		if _, err := ans(js).replies(threads); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.60s: err %v, want %q", js, err, want)
		}
	}
	rs, err := ans(`{"summary": "x", "replies": [{"thread": "T1", "body": " Because. "}]}`).replies(threads)
	if err != nil || len(rs) != 1 || rs[0].Body != "Because." || rs[0].LastComment != "C1" || rs[0].Quote != "why?" {
		t.Fatalf("%+v %v", rs, err)
	}
}
