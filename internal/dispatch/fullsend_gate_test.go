package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
)

// gateDispatcher has an approved epic whose fullsend piece acme/app#2 has
// the coder bot's PR 40 open.
func gateDispatcher(t *testing.T) (*Dispatcher, *commentGitHub) {
	t.Helper()
	d, g := fullsendDispatcher(t)
	piece := node(2, epic.NodeInProgress)
	piece.PR = 40
	withEpic(d, time.Now().Add(-time.Hour), piece)
	return d, g
}

func readyPR() model.Item {
	return coderPR(func(it *model.Item) { it.Labels = []string{"ready-for-merge"} })
}

// addGate files a read gate review on the PR's head.
func addGate(d *Dispatcher, head, event string, findings int, fix *time.Time, advisory bool) {
	res := &reviewResult{Verdict: event, Event: event, Posted: true, ReviewURL: "https://github.com/acme/app/pull/40#pullrequestreview-1", HeadSHA: head}
	for i := range findings {
		res.Findings = append(res.Findings, reviewFinding{ID: "F" + string(rune('1'+i)), Severity: "high", File: "a.go", Line: 10 + i, Title: "t", Change: "c"})
	}
	now := time.Now()
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: head, Started: now.Add(-time.Duration(len(d.gate)+1) * time.Minute), Read: &now, Result: res, Fix: fix, Advisory: advisory})
	d.mu.Unlock()
}

func TestGateStages(t *testing.T) {
	ago := func(d time.Duration) *time.Time { at := time.Now().Add(-d); return &at }
	cases := []struct {
		name   string
		it     model.Item
		setup  func(d *Dispatcher)
		kind   StageKind
		act    gateAct
		reason string
		passed bool
	}{
		{name: "not ready", it: coderPR(nil), kind: "", reason: ""},
		{name: "ready", it: readyPR(), kind: StageNext, act: gateStart, reason: "uf review: fullsend says ready-for-merge"},
		{name: "review running", it: readyPR(), setup: func(d *Dispatcher) {
			d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: coderHead, Started: time.Now(), Path: "/tmp/x"})
		}, kind: StageWait, reason: "uf review running"},
		{name: "no result", it: readyPR(), setup: func(d *Dispatcher) {
			now := time.Now()
			d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: coderHead, Read: &now, Err: "the review posted nothing"})
		}, kind: StageNeedsYou, reason: "uf review: the review posted nothing"},
		{name: "changes requested", it: readyPR(), setup: func(d *Dispatcher) { addGate(d, coderHead, "REQUEST_CHANGES", 2, nil, false) },
			kind: StageNext, act: gateFix, reason: "/fs-fix: 2 finding(s) from uf review"},
		{name: "fix posted", it: readyPR(), setup: func(d *Dispatcher) { addGate(d, coderHead, "REQUEST_CHANGES", 2, ago(5*time.Minute), false) },
			kind: StageWait, reason: "posted /fs-fix from uf review 5m0s ago; fullsend is on it"},
		{name: "fix left the head", it: readyPR(), setup: func(d *Dispatcher) { addGate(d, coderHead, "REQUEST_CHANGES", 2, ago(2*time.Hour), false) },
			kind: StageNeedsYou, reason: "fullsend's fix of uf review left the PR at c0ffee00"},
		{name: "fullsend fixing", it: coderPR(nil), setup: func(d *Dispatcher) { addGate(d, "old", "REQUEST_CHANGES", 1, ago(time.Minute), false) },
			kind: ""},
		{name: "out of rounds", it: readyPR(), setup: func(d *Dispatcher) {
			for _, h := range []string{"h1", "h2", "h3"} {
				addGate(d, h, "REQUEST_CHANGES", 1, ago(3*time.Hour), false)
			}
			addGate(d, coderHead, "REQUEST_CHANGES", 1, nil, false)
		}, kind: StageNeedsYou, reason: "uf review still asks for changes after 3 /fs-fix rounds: https://github.com/acme/app/pull/40#pullrequestreview-1"},
		{name: "advisories", it: readyPR(), setup: func(d *Dispatcher) { addGate(d, coderHead, "APPROVE", 1, nil, false) },
			kind: StageNext, act: gateFix, reason: "/fs-fix: 1 advisory finding(s) before the merge"},
		{name: "advisories after their round", it: readyPR(), setup: func(d *Dispatcher) {
			addGate(d, "h1", "APPROVE", 2, ago(2*time.Hour), true)
			addGate(d, coderHead, "APPROVE", 1, nil, false)
		}, kind: "", passed: true},
		{name: "clean", it: readyPR(), setup: func(d *Dispatcher) { addGate(d, coderHead, "APPROVE", 0, nil, false) }, kind: "", passed: true},
		{name: "clean, threads open, rules require resolution", it: coderPR(func(it *model.Item) {
			it.Labels, it.Thread, it.ThreadsRequired = []string{"ready-for-merge"}, 1, true
		}), setup: func(d *Dispatcher) { addGate(d, coderHead, "APPROVE", 0, nil, false) },
			kind: StageNeedsYou, reason: "uf review approved; unresolved conversations block the merge", passed: true},
		{name: "clean, threads open, rules don't hold on them", it: coderPR(func(it *model.Item) {
			it.Labels, it.Thread = []string{"ready-for-merge"}, 1
		}), setup: func(d *Dispatcher) { addGate(d, coderHead, "APPROVE", 0, nil, false) }, passed: true},
		{name: "comment", it: readyPR(), setup: func(d *Dispatcher) { addGate(d, coderHead, "COMMENT", 0, nil, false) },
			kind: StageNeedsYou, reason: "uf review posted comment, not a verdict the gate reads"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := gateDispatcher(t)
			if c.setup != nil {
				c.setup(d)
			}
			st, act, ok := d.gateStage(c.it)
			if !ok {
				st = Stage{}
			}
			if st.Kind != c.kind || act != c.act || (c.reason != "" && st.Reason != c.reason) {
				t.Errorf("stage = %+v act %d, want %s %d %q", st, act, c.kind, c.act, c.reason)
			}
			if got := d.gatePassed(c.it); got != c.passed {
				t.Errorf("passed = %v", got)
			}
		})
	}
}

// The gate is only for an epic piece's PR: another coder-bot PR, labelled
// ready-for-merge, isn't reviewed.
func TestGateScope(t *testing.T) {
	d, _ := gateDispatcher(t)
	other := coderPR(func(it *model.Item) { it.Num, it.Labels = 41, []string{"ready-for-merge"} })
	if _, _, ok := d.gateStage(other); ok {
		t.Error("gated a PR that isn't a piece's")
	}
	// Through Stage: the review is next.
	if st := d.Stage(readyPR(), nil); st.Kind != StageNext || st.Task != TaskReview {
		t.Errorf("Stage = %+v", st)
	}
}

func TestGateFixPost(t *testing.T) {
	d, g := gateDispatcher(t)
	addGate(d, coderHead, "REQUEST_CHANGES", 1, nil, false)
	if _, err := d.runGate(context.Background(), readyPR()); err != nil {
		t.Fatal(err)
	}
	if len(g.bodies) != 1 || !strings.HasPrefix(g.bodies[0], "/fs-fix uf review requested changes (https://github.com/acme/app/pull/40#pullrequestreview-1)") {
		t.Fatalf("posted %q", g.bodies)
	}
	gs := d.gateReviewsOn("acme/app#40")
	if gs[0].Fix == nil || gs[0].Advisory {
		t.Errorf("gate = %+v", gs[0])
	}
	if h := d.CommentHistory(); len(h) != 1 || h[0].Name != "fs-fix" || h[0].Epic != "acme/app#100" {
		t.Errorf("history = %+v", h)
	}
	if st, _, _ := d.gateStage(readyPR()); st.Kind != StageWait {
		t.Errorf("after the post: %+v", st)
	}
}

func TestGateInstruction(t *testing.T) {
	r := reviewResult{ReviewURL: "https://x/r/1", Findings: []reviewFinding{
		{ID: "F2", Severity: "low", File: "b.go", Title: "naming", Change: "rename x", Check: "go test ./..."},
		{ID: "F1", Severity: "critical", File: "a.go", Line: 3, Title: "nil deref\non error", Change: "check err", Check: "go test ./..."},
	}}
	got := gateInstruction(r, false)
	want := "uf review requested changes (https://x/r/1). Make these changes:\n\n" +
		"1. [CRITICAL] a.go:3: nil deref on error\n   Change: check err\n   (uf-finding:F1)\n" +
		"2. [LOW] b.go: naming\n   Change: rename x\n   (uf-finding:F2)\n\n" +
		"Then check:\n- go test ./..."
	if got != want {
		t.Errorf("instruction =\n%s\nwant\n%s", got, want)
	}
	if !strings.HasPrefix(gateInstruction(r, true), "uf review approved with advisories (https://x/r/1). Address these before the merge:") {
		t.Error("advisory heading")
	}
	// Too long: the least severe go first, and it says so.
	big := reviewResult{ReviewURL: "u"}
	for range 60 {
		big.Findings = append(big.Findings, reviewFinding{Severity: "low", File: "z.go", Title: strings.Repeat("x", 200)})
	}
	big.Findings = append(big.Findings, reviewFinding{Severity: "high", File: "keep.go", Title: "keep"})
	s := gateInstruction(big, false)
	if len(s) > fullsendInstructionMax-len("/fs-fix ") || !strings.Contains(s, "1. [HIGH] keep.go: keep") || !strings.Contains(s, "less severe finding(s) for length") {
		t.Errorf("long instruction: %d bytes, %q…", len(s), s[:120])
	}
}

func TestReadGateResult(t *testing.T) {
	d, _ := gateDispatcher(t)
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	start := time.Now()
	ok := write("ok.json", `{"verdict":"REQUEST CHANGES","event":"REQUEST_CHANGES","posted":true,"review_url":"u","head_sha":"`+coderHead+`","mode":"full","findings":[{"id":"F1","severity":"high","file":"a.go","line":3,"title":"t","change":"c","check":"go test"}],"resolved":[]}`)
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: "stale", Started: start, Path: ok})
	d.mu.Unlock()
	r := Record{Task: TaskReview, Ref: "acme/app#40", StartedAt: start.Add(time.Second)}
	d.readGateResult(context.Background(), Machine{Local: true}, r, false, "")
	gs := d.gateReviewsOn("acme/app#40")
	if gs[0].Read == nil || gs[0].Err != "" || gs[0].Path != "" || gs[0].Head != coderHead || len(gs[0].Result.Findings) != 1 {
		t.Fatalf("gate = %+v", gs[0])
	}
	if _, err := os.Stat(ok); !os.IsNotExist(err) {
		t.Error("the result file stayed")
	}

	nothing := write("none.json", `{"verdict":"APPROVE","event":"APPROVE","posted":false}`)
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: coderHead, Started: start, Path: nothing})
	d.mu.Unlock()
	d.readGateResult(context.Background(), Machine{Local: true}, r, false, "")
	if gs := d.gateReviewsOn("acme/app#40"); gs[1].Err != `the review posted nothing (verdict "APPROVE")` {
		t.Errorf("unposted: %+v", gs[1])
	}

	// A failed run with no file says why; a cancelled one is forgotten.
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: "h", Started: start, Path: filepath.Join(dir, "missing.json")})
	d.mu.Unlock()
	d.readGateResult(context.Background(), Machine{Local: true}, r, false, "opencode exited 1")
	if gs := d.gateReviewsOn("acme/app#40"); gs[2].Err != "the review run failed: opencode exited 1" {
		t.Errorf("failed: %+v", gs[2])
	}
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: "h2", Started: start, Path: filepath.Join(dir, "gone.json")})
	d.mu.Unlock()
	d.readGateResult(context.Background(), Machine{Local: true}, r, true, "")
	if gs := d.gateReviewsOn("acme/app#40"); len(gs) != 3 {
		t.Errorf("cancelled run kept: %d", len(gs))
	}
	// A review run that isn't the gate's reads nothing.
	d.readGateResult(context.Background(), Machine{Local: true}, Record{Task: TaskCI, Ref: "acme/app#40"}, false, "")
}

// Auto-merge takes a gated PR once the gate passes, as if it were yours.
func TestGateAutoMergeOwned(t *testing.T) {
	d, _ := gateDispatcher(t)
	it := readyPR()
	it.RequiredReviews, it.AutoMergeAllowed, it.ReviewDecision = 1, true, "REVIEW_REQUIRED"
	cfg := d.o().AutoMerge
	cfg.Enabled, cfg.Orgs = true, []string{"acme"}
	if a := autoMergeActionFor(it, cfg, mergeOwned(it) || d.gatePassed(it), model.Item{}, false, ""); a != mergeNone {
		t.Errorf("before the gate: %v", a)
	}
	addGate(d, coderHead, "APPROVE", 0, nil, false)
	if a := autoMergeActionFor(it, cfg, mergeOwned(it) || d.gatePassed(it), model.Item{}, false, ""); a == mergeNone {
		t.Error("after the gate: none")
	}
}

// A review that can't start leaves nothing behind: the gate tries again.
func TestGateReviewStartFails(t *testing.T) {
	d, _ := gateDispatcher(t)
	d.opts.Tasks["review"] = config.TaskConfig{Command: "/uf.review-pr {num}"}
	if _, err := d.runGate(context.Background(), readyPR()); err == nil {
		t.Fatal("started with no machine")
	}
	if gs := d.gateReviewsOn("acme/app#40"); len(gs) != 0 {
		t.Errorf("gate = %+v", gs)
	}
	if p := gateResultPath(readyPR(), time.Unix(0, 7)); p != "/tmp/gh-hud-gate-acme-app-40-7.json" {
		t.Errorf("path = %q", p)
	}
}

// outOfRounds has three changes-requested rounds on old heads and a
// fourth review asking for changes on the head.
func outOfRounds(d *Dispatcher) {
	at := time.Now().Add(-3 * time.Hour)
	for i := range gateRounds {
		addGate(d, "0ld"+string(rune('a'+i))+strings.Repeat("0", 36), "REQUEST_CHANGES", 1, &at, false)
	}
	addGate(d, coderHead, "REQUEST_CHANGES", 2, nil, false)
}

// Past the rounds, the next /fs-fix is a proposal gh-hud files itself, with
// no supervisor: approving posts it as you and counts as a round.
func TestGateProposal(t *testing.T) {
	d, g := gateDispatcher(t)
	outOfRounds(d)
	it := readyPR()
	d.updateTrain([]model.Item{it})
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Kind != CaseFullsend || cs[0].Check != gateCaseCheck || cs[0].PR != 40 {
		t.Fatalf("cases = %+v", cs)
	}
	if st := d.Stage(it, nil); st.Kind != StageNeedsYou || st.Reason != "uf review still asks for changes after 3 /fs-fix rounds" {
		t.Errorf("before the proposal: %+v", st)
	}

	notes := d.superviseRuns()
	ps := d.Proposals()
	if len(ps) != 1 || ps[0].Status != ProposalPending || ps[0].Decision.By != gateProposer ||
		!strings.HasPrefix(ps[0].Decision.Command, "/fs-fix uf review requested changes (") {
		t.Fatalf("proposals = %+v", ps)
	}
	if len(notes) != 1 || !strings.HasPrefix(notes[0], "gh-hud proposes /fs-fix") {
		t.Errorf("notes = %q", notes)
	}
	if d.supRunning[cs[0].ID] {
		t.Error("the supervisor looks at the gate's case")
	}
	if st := d.Stage(it, nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "approve: /fs-fix uf review") {
		t.Errorf("pending: %+v", st)
	}
	if again := d.superviseRuns(); len(again) != 0 || len(d.Proposals()) != 1 {
		t.Errorf("filed twice: %q", again)
	}

	if err := d.Approve(ps[0].ID); err != nil {
		t.Fatal(err)
	}
	if len(g.bodies) != 1 || g.bodies[0] != ps[0].Decision.Command {
		t.Fatalf("posted %q", g.bodies)
	}
	gs := d.gateReviewsOn("acme/app#40")
	if last := gs[len(gs)-1]; last.Fix == nil || last.Advisory {
		t.Errorf("the round isn't recorded: %+v", last)
	}
	// The case closes with the post; the gate waits for fullsend.
	d.updateTrain([]model.Item{it})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("cases after the post = %+v", cs)
	}
	if st := d.Stage(it, nil); st.Kind != StageWait || !strings.HasPrefix(st.Reason, "posted /fs-fix from uf review") {
		t.Errorf("after approval: %+v", st)
	}
}

// Rejecting leaves the PR to you, and nothing is posted.
func TestGateProposalRejected(t *testing.T) {
	d, g := gateDispatcher(t)
	outOfRounds(d)
	it := readyPR()
	d.updateTrain([]model.Item{it})
	d.superviseRuns()
	ps := d.Proposals()
	if len(ps) != 1 {
		t.Fatalf("proposals = %+v", ps)
	}
	if err := d.Reject(ps[0].ID); err != nil {
		t.Fatal(err)
	}
	d.superviseRuns()
	if len(g.bodies) != 0 || len(d.Proposals()) != 1 {
		t.Errorf("posted %q; proposals %+v", g.bodies, d.Proposals())
	}
	if st := d.Stage(it, nil); st.Kind != StageNeedsYou || st.Reason != "uf review: yours (you rejected another /fs-fix)" {
		t.Errorf("rejected: %+v", st)
	}
}

// Within the rounds there is no case: the gate posts by rule.
func TestGateNoCaseWithinRounds(t *testing.T) {
	d, _ := gateDispatcher(t)
	addGate(d, coderHead, "REQUEST_CHANGES", 1, nil, false)
	d.updateTrain([]model.Item{readyPR()})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("cases = %+v", cs)
	}
}

// fixQuery answers readFixCommits with the PR's commit authors, one page.
func fixQuery(authors ...string) func(context.Context, string, any) error {
	return func(_ context.Context, q string, out any) error {
		if !strings.Contains(q, "commits(first: 100") {
			return errors.New("test: unexpected query")
		}
		var nodes []string
		for _, a := range authors {
			nodes = append(nodes, fmt.Sprintf(`{"commit":{"author":{"name":%q}}}`, a))
		}
		return json.Unmarshal([]byte(`{"repository":{"pullRequest":{"commits":{"pageInfo":{"hasNextPage":false},"nodes":[`+strings.Join(nodes, ",")+`]}}}}`), out)
	}
}

func fixAuthors(n int) []string {
	out := []string{"fullsend-code"}
	for range n {
		out = append(out, fixCommitAuthor)
	}
	return append(out, "Wayne Sun")
}

// gh-hud counts fullsend's fix commits per head, as fullsend does, and
// says how many runs are spent on the PR's stage.
func TestFixRunsCounted(t *testing.T) {
	d, _ := gateDispatcher(t)
	d.ghQuery = fixQuery(fixAuthors(3)...)
	it := readyPR()
	d.countFixRuns(context.Background(), []model.Item{it, coderPR(func(x *model.Item) { x.Author = "alice" })})
	if r, ok := d.fixRunsOn(it.Ref(), coderHead); !ok || r.Done != 3 {
		t.Fatalf("runs = %+v, %v", r, ok)
	}
	if len(d.fixCounts) != 1 {
		t.Errorf("counted a PR fullsend doesn't own: %+v", d.fixCounts)
	}
	if w := d.fixRunWords(it.Ref(), coderHead, []string{"fullsend-fix-budget/3"}); w != "fix runs: 3 of 10; automatic stop past 3" {
		t.Errorf("words = %q", w)
	}
	// A moved head is counted again; the old count doesn't stand for it.
	if _, ok := d.fixRunsOn(it.Ref(), "d00d"); ok {
		t.Error("count held for another head")
	}
	// A failed read leaves no count: fullsend decides.
	d.ghQuery = func(context.Context, string, any) error { return errors.New("down") }
	moved := it
	moved.HeadOID = "d00d000000000000000000000000000000000000"
	d.countFixRuns(context.Background(), []model.Item{moved})
	if _, ok := d.fixRunsOn(it.Ref(), moved.HeadOID); ok || d.fixSpent(it.Ref(), moved.HeadOID) != "" {
		t.Error("a failed read counted")
	}
}

func TestFixBudget(t *testing.T) {
	for _, c := range []struct {
		labels []string
		want   int
	}{
		{nil, 5},
		{[]string{"fullsend-fix-budget/3"}, 3},
		{[]string{"fullsend-fix-budget/4", "Fullsend-Fix-Budget/2"}, 2},
		{[]string{"fullsend-fix-budget/7", "fullsend-fix-budget/0", "fullsend-fix-budget/03", "fullsend-fix-budget/x"}, 5},
	} {
		if got := fixBudget(c.labels); got != c.want {
			t.Errorf("fixBudget(%v) = %d, want %d", c.labels, got, c.want)
		}
	}
}

// With fullsend's 10 fix runs spent, gh-hud posts no /fs-fix: not by rule,
// not from uf review, not a supervisor's or gate's proposal.
func TestFixRunsSpent(t *testing.T) {
	d, g := gateDispatcher(t)
	d.ghQuery = fixQuery(fixAuthors(fixHumanCap)...)
	it := readyPR()
	d.countFixRuns(context.Background(), []model.Item{it})

	addGate(d, coderHead, "REQUEST_CHANGES", 1, nil, false)
	if st, act, _ := d.gateStage(it); st.Kind != StageNeedsYou || act != gateNone ||
		st.Reason != "uf review asks for changes, but fullsend's fix runs are spent: 10 of 10 on this PR" {
		t.Errorf("gate: %+v %v", st, act)
	}
	conflict := coderPR(func(x *model.Item) { x.Merge = "⚠️" })
	if st := d.fixStage(conflict, Stage{Kind: StageNext, Task: TaskRebase}); st.Kind != StageNeedsYou || !strings.Contains(st.Reason, "spent") {
		t.Errorf("rebase by rule: %+v", st)
	}
	if len(g.bodies) != 0 {
		t.Errorf("posted %q", g.bodies)
	}

	// Approved with advisories: no runs left for them, so they don't hold
	// the merge.
	d2, _ := gateDispatcher(t)
	d2.ghQuery = fixQuery(fixAuthors(fixHumanCap)...)
	d2.countFixRuns(context.Background(), []model.Item{it})
	addGate(d2, coderHead, "APPROVE", 2, nil, false)
	if st, act, ok := d2.gateStage(it); ok || act != gateNone {
		t.Errorf("advisories, runs spent: %+v %v %v", st, act, ok)
	}
	if !d2.gatePassed(it) {
		t.Error("the gate holds the merge for advisories it can't send")
	}
}

// Past the gate's rounds with runs spent, no proposal: nothing to approve.
func TestGateNoProposalWhenSpent(t *testing.T) {
	d, _ := gateDispatcher(t)
	outOfRounds(d)
	d.ghQuery = fixQuery(fixAuthors(fixHumanCap)...)
	it := readyPR()
	d.countFixRuns(context.Background(), []model.Item{it})
	d.updateTrain([]model.Item{it})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("cases = %+v", cs)
	}
	if st := d.Stage(it, nil); st.Kind != StageNeedsYou || !strings.Contains(st.Reason, "spent") {
		t.Errorf("stage = %+v", st)
	}
}

// A gate review that posted nothing because my review with its verdict
// already stands on the head it read counts as that review, whatever
// spelling the verdict came in. A result that recorded no head, or a
// standing read GitHub can't answer, counts as nothing.
func TestGateVerdictStands(t *testing.T) {
	cases := []struct {
		name     string
		verdict  string // the verdict the review run wrote into its result file
		head     string // the head_sha the result file carries; "" means the run recorded none
		answer   string
		queryErr error  // when set, the GitHub read of the standing reviews fails
		event    string // the event a counted result carries; "" means not counted
		passes   bool   // whether the counted result passes the merge gate
	}{
		{"approval stands", "APPROVE", coderHead, standingAnswer(coderHead, "me", coderHead, "APPROVED"), nil, "APPROVE", true},
		{"my changes-requested review stands", "REQUEST_CHANGES", coderHead, standingAnswer(coderHead, "me", coderHead, "APPROVED", "CHANGES_REQUESTED"), nil, "REQUEST_CHANGES", false},
		{"another verdict stands", "APPROVE", coderHead, standingAnswer(coderHead, "me", coderHead, "CHANGES_REQUESTED"), nil, "", false},
		{"approval of another head", "APPROVE", coderHead, standingAnswer(coderHead, "me", "old", "APPROVED"), nil, "", false},
		{"someone else's approval", "APPROVE", coderHead, standingAnswer(coderHead, "alice", coderHead, "APPROVED"), nil, "", false},
		{"result recorded no head", "APPROVE", "", standingAnswer(coderHead, "me", coderHead, "APPROVED"), nil, "", false},
		{"GitHub unreachable", "APPROVE", coderHead, "", errors.New("down"), "", false},
		{"padded approved spelling", " approved ", coderHead, standingAnswer(coderHead, "me", coderHead, "APPROVED"), nil, "APPROVE", true},
		{"request changes with a space", "request changes", coderHead, standingAnswer(coderHead, "me", coderHead, "CHANGES_REQUESTED"), nil, "REQUEST_CHANGES", false},
		{"CHANGES_REQUESTED spelling", "CHANGES_REQUESTED", coderHead, standingAnswer(coderHead, "me", coderHead, "CHANGES_REQUESTED"), nil, "REQUEST_CHANGES", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d, _ := gateDispatcher(t)
			d.ghQuery = func(_ context.Context, q string, out any) error {
				for _, want := range []string{"headRefOid", "state", "url", "commit { oid }"} {
					if !strings.Contains(q, want) {
						t.Errorf("query = %s", q)
					}
				}
				if c.queryErr != nil {
					return c.queryErr
				}
				return json.Unmarshal([]byte(c.answer), out)
			}
			p := filepath.Join(t.TempDir(), "r.json")
			if err := os.WriteFile(p, []byte(`{"verdict":"`+c.verdict+`","event":null,"posted":false,"head_sha":"`+c.head+`","mode":"full","findings":[]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			d.mu.Lock()
			d.gate = append(d.gate, gateReview{Ref: "acme/app#40", Head: coderHead, Started: start, Path: p})
			d.mu.Unlock()
			d.readGateResult(context.Background(), Machine{Local: true}, Record{Task: TaskReview, Ref: "acme/app#40", Repo: "acme/app", Num: 40, StartedAt: start.Add(time.Second)}, false, "")
			g := d.gateReviewsOn("acme/app#40")[0]
			if c.event == "" {
				// The Err string becomes the user-facing StageNeedsYou
				// reason, so pin it exactly (TestReadGateResult's
				// convention) instead of just checking it's non-empty.
				want := fmt.Sprintf("the review posted nothing (verdict %q)", c.verdict)
				if g.Err != want || g.Result != nil {
					t.Errorf("gate = %+v, want Err %q and no result", g, want)
				}
				return
			}
			if g.Err != "" || g.Result == nil || g.Result.Event != c.event || g.Result.ReviewURL != "https://example/review/1" {
				t.Fatalf("gate = %+v", g)
			}
			if passes := d.gatePassed(readyPR()); passes != c.passes {
				t.Errorf("gatePassed = %v, want %v", passes, c.passes)
			}
		})
	}
}
