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

	"github.com/jflowers/gh-hud/internal/epic"
)

func intp(n int) *int { return &n }

// reviewNode is one review in a reviewPostedQuery answer.
func reviewNode(login, at, state, oid string, comments int) string {
	return fmt.Sprintf(`{"author":{"login":%q},"submittedAt":%q,"state":%q,"commit":{"oid":%q},"comments":{"totalCount":%d}}`,
		login, at, state, oid, comments)
}

func postedAnswer(head string, reviews, comments []string) string {
	return fmt.Sprintf(`{"viewer":{"login":"me"},"repository":{"pullRequest":{"headRefOid":%q,"reviews":{"nodes":[%s]},"comments":{"nodes":[%s]}}}}`,
		head, strings.Join(reviews, ","), strings.Join(comments, ","))
}

// reviewPosted says what the run posted, not only that it did.
func TestReviewPostedMark(t *testing.T) {
	start := time.Date(2026, 12, 10, 16, 0, 0, 0, time.UTC)
	before := start.Add(-time.Hour).Format(time.RFC3339)
	after := start.Add(5 * time.Minute).Format(time.RFC3339)
	later := start.Add(9 * time.Minute).Format(time.RFC3339)
	myComment := fmt.Sprintf(`{"author":{"login":"me"},"createdAt":%q}`, after)
	cases := []struct {
		name   string
		answer string
		want   *postedMark
	}{
		{"bot review with findings", postedAnswer("h1", []string{reviewNode("uf-divisor", after, "CHANGES_REQUESTED", "h1", 3)}, nil),
			&postedMark{Verdict: "CHANGES_REQUESTED", Findings: intp(3)}},
		{"newest of two reviews since the start", postedAnswer("h1", []string{
			reviewNode("me", after, "COMMENTED", "h1", 4), reviewNode("me", later, "APPROVED", "h1", 1)}, nil),
			&postedMark{Verdict: "APPROVED", Findings: intp(1)}},
		{"a review beats a comment", postedAnswer("h1", []string{reviewNode("me", after, "APPROVED", "h1", 0)}, []string{myComment}),
			&postedMark{Verdict: "APPROVED", Findings: intp(0)}},
		{"my review standing on the head", postedAnswer("h1", []string{reviewNode("me", before, "CHANGES_REQUESTED", "h1", 2)}, nil),
			&postedMark{Verdict: "CHANGES_REQUESTED", Findings: intp(2)}},
		{"my review of an older head doesn't stand", postedAnswer("h2", []string{reviewNode("me", before, "APPROVED", "h0", 2)}, nil), nil},
		{"only a comment", postedAnswer("h1", nil, []string{myComment}),
			&postedMark{Verdict: commentVerdict}},
		{"someone else's review", postedAnswer("h1", []string{reviewNode("alice", after, "APPROVED", "h1", 5)}, nil), nil},
		{"nothing", postedAnswer("h1", nil, nil), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.ghQuery = func(_ context.Context, q string, out any) error {
				if !strings.Contains(q, "comments { totalCount }") {
					t.Errorf("query doesn't ask for review comments: %s", q)
				}
				return json.Unmarshal([]byte(tc.answer), out)
			}
			r := Record{Task: TaskReview, Ref: "acme/r#7", Repo: "acme/r", Num: 7, StartedAt: start}
			got, err := d.reviewPosted(context.Background(), r)
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(markString(got)) != fmt.Sprint(markString(tc.want)) {
				t.Errorf("mark = %s, want %s", markString(got), markString(tc.want))
			}
		})
	}
}

func markString(m *postedMark) string {
	if m == nil {
		return "nil"
	}
	if m.Findings == nil {
		return m.Verdict + "/?"
	}
	return fmt.Sprintf("%s/%d", m.Verdict, *m.Findings)
}

// A trial review run keeps its verdict and findings on its record; a run
// outside the trial doesn't.
func TestFinishTrialReviewRecordsCheck(t *testing.T) {
	for _, arm := range []string{armRipwire, ""} {
		t.Run("arm="+arm, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			start := time.Now().UTC()
			rec := Record{Task: TaskReview, Ref: "acme/r#7", Repo: "acme/r", Num: 7, Arm: arm,
				Runner: "herdr", Mode: modeTUI, PaneID: "w1:p1", StartedAt: start, SessionID: "ses_1", Worked: true}
			d.export = func(context.Context, Machine, string, string) (string, error) {
				return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":"Review posted."}]}]}`, nil
			}
			at := start.Add(time.Minute).Format(time.RFC3339)
			d.ghQuery = func(_ context.Context, _ string, out any) error {
				return json.Unmarshal([]byte(postedAnswer("h1", []string{reviewNode("me", at, "CHANGES_REQUESTED", "h1", 4)}, nil)), out)
			}
			d.records = []Record{rec}
			d.finishRecord(rec, nil, false)
			got := d.records[0].Trial
			if arm == "" {
				if got != nil {
					t.Errorf("Trial = %+v outside the trial, want nil", *got)
				}
				return
			}
			if got == nil || got.Verdict != "CHANGES_REQUESTED" || got.Findings == nil || *got.Findings != 4 || got.SettledAt != nil {
				t.Fatalf("Trial = %+v, want CHANGES_REQUESTED with 4 findings", got)
			}
		})
	}
}

func TestSettleTrial(t *testing.T) {
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	soon := start.Add(2 * 24 * time.Hour)
	late := start.Add(trialSettleMax)
	feedback := Record{Task: TaskFeedback, Ref: "acme/r#7", Repo: "acme/r", Num: 7, Arm: armControl, StartedAt: start}
	issue := Record{Task: TaskIssue, Ref: "acme/r#3", Repo: "acme/r", Num: 3, Arm: armRipwire, StartedAt: start}
	round := func(at time.Duration, mut func(*Record)) Record {
		r := Record{Task: TaskFeedback, Ref: "acme/r#7", Repo: "acme/r", Num: 7, StartedAt: start.Add(at)}
		if mut != nil {
			mut(&r)
		}
		return r
	}
	// Rounds count feedback runs on the same PR, after the run, that took
	// part: the first two here.
	others := []Record{
		round(time.Hour, nil),
		round(2*time.Hour, nil),
		round(-time.Hour, nil), // before the run
		round(3*time.Hour, func(r *Record) { r.Cancelled = true }),
		round(4*time.Hour, func(r *Record) { r.Moot = "PR merged" }),
		round(5*time.Hour, func(r *Record) { r.Ref, r.Num = "acme/r#8", 8 }),
	}
	cases := []struct {
		name    string
		rec     Record
		fact    epic.Fact
		ok      bool
		now     time.Time
		want    TrialCheck
		settled bool
		changed bool
	}{
		{name: "feedback PR merged after two more rounds", rec: feedback, fact: epic.Fact{Kind: "PullRequest", State: "MERGED", Merged: true}, ok: true, now: soon,
			want: TrialCheck{PR: 7, Landed: landedMerged, Rounds: 2}, settled: true, changed: true},
		{name: "feedback PR closed", rec: feedback, fact: epic.Fact{Kind: "PullRequest", State: "CLOSED"}, ok: true, now: soon,
			want: TrialCheck{PR: 7, Landed: landedClosed, Rounds: 2}, settled: true, changed: true},
		{name: "feedback PR still open: PR noted, not settled", rec: feedback, fact: epic.Fact{Kind: "PullRequest", State: "OPEN"}, ok: true, now: soon,
			want: TrialCheck{PR: 7}, changed: true},
		{name: "feedback PR open past the limit", rec: feedback, fact: epic.Fact{Kind: "PullRequest", State: "OPEN"}, ok: true, now: late,
			want: TrialCheck{PR: 7, Landed: landedOpen, Rounds: 2}, settled: true, changed: true},
		{name: "no answer within the limit changes nothing", rec: feedback, now: soon, want: TrialCheck{}},
		{name: "no answer past the limit is unknown", rec: feedback, now: late,
			want: TrialCheck{Landed: landedUnknown}, settled: true, changed: true},
		{name: "issue closed by a merged PR", rec: issue, fact: epic.Fact{Kind: "Issue", State: "CLOSED", ClosedBy: []int{7}}, ok: true, now: soon,
			want: TrialCheck{PR: 7, Landed: landedMerged, Rounds: 2}, settled: true, changed: true},
		{name: "issue closed without a PR", rec: issue, fact: epic.Fact{Kind: "Issue", State: "CLOSED"}, ok: true, now: soon,
			want: TrialCheck{Landed: landedClosed}, settled: true, changed: true},
		{name: "issue with an open PR", rec: issue, fact: epic.Fact{Kind: "Issue", State: "OPEN", OpenPRs: []int{7}}, ok: true, now: soon,
			want: TrialCheck{PR: 7}, changed: true},
		{name: "issue run's own PR wins over a linked one", rec: func() Record { r := issue; r.PR = 9; return r }(),
			fact: epic.Fact{Kind: "Issue", State: "OPEN", OpenPRs: []int{7}}, ok: true, now: soon,
			want: TrialCheck{PR: 9}, changed: true},
		{name: "a fact of the wrong kind is ignored", rec: feedback, fact: epic.Fact{Kind: "Issue", State: "CLOSED"}, ok: true, now: soon, want: TrialCheck{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := tc.rec
			recs := append([]Record{rec}, others...)
			changed := settleTrial(&rec, tc.fact, tc.ok, recs, tc.now)
			if changed != tc.changed {
				t.Errorf("changed = %v, want %v", changed, tc.changed)
			}
			got := TrialCheck{}
			if rec.Trial != nil {
				got = *rec.Trial
			}
			if (got.SettledAt != nil) != tc.settled {
				t.Errorf("SettledAt = %v, want settled %v", got.SettledAt, tc.settled)
			}
			if tc.settled && !got.SettledAt.Equal(tc.now) {
				t.Errorf("SettledAt = %v, want %v", got.SettledAt, tc.now)
			}
			got.SettledAt = nil
			if got != tc.want {
				t.Errorf("check = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Only finished trial feedback and issue runs that took part and aren't
// settled wait for the landing pass.
func TestTrialPending(t *testing.T) {
	now := time.Now()
	done := 0
	base := Record{Task: TaskFeedback, Arm: armControl, ExitCode: &done}
	cases := []struct {
		name string
		mut  func(*Record)
		want bool
	}{
		{"finished trial feedback run", nil, true},
		{"issue run with an agent suffix", func(r *Record) { r.Task = "issue@claude" }, true},
		{"review run", func(r *Record) { r.Task = TaskReview }, false},
		{"not in the trial", func(r *Record) { r.Arm = "" }, false},
		{"still running", func(r *Record) { r.ExitCode = nil }, false},
		{"cancelled", func(r *Record) { r.Cancelled = true }, false},
		{"moot", func(r *Record) { r.Moot = "PR merged" }, false},
		{"PR known, not settled", func(r *Record) { r.Trial = &TrialCheck{PR: 7} }, true},
		{"settled", func(r *Record) { r.Trial = &TrialCheck{Landed: landedMerged, SettledAt: &now} }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := base
			if tc.mut != nil {
				tc.mut(&r)
			}
			if got := trialPending(r); got != tc.want {
				t.Errorf("trialPending = %v, want %v", got, tc.want)
			}
		})
	}
}

// The pass asks GitHub once for the pending refs, saves what settled, and
// waits trialSettleEvery before asking again.
func TestSettleTrialAtPaces(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	if !d.owns() {
		t.Fatal("test dispatcher doesn't own the hub")
	}
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	done := 0
	d.records = []Record{
		{Task: TaskFeedback, Ref: "acme/r#7", Repo: "acme/r", Num: 7, Arm: armControl, StartedAt: start, ExitCode: &done},
		{Task: TaskFeedback, Ref: "acme/r#7", Repo: "acme/r", Num: 7, Arm: armControl, StartedAt: start.Add(time.Hour), ExitCode: &done},
		{Task: TaskReview, Ref: "acme/r#9", Repo: "acme/r", Num: 9, Arm: armControl, StartedAt: start, ExitCode: &done},
	}
	var queries []string
	d.ghQuery = func(_ context.Context, q string, out any) error {
		queries = append(queries, q)
		return json.Unmarshal([]byte(`{"r0":{"issueOrPullRequest":{"__typename":"PullRequest","state":"MERGED","merged":true}}}`), out)
	}
	now := start.Add(24 * time.Hour)
	d.settleTrialAt(context.Background(), now)
	if len(queries) != 1 || !strings.Contains(queries[0], "issueOrPullRequest(number: 7)") || strings.Contains(queries[0], "number: 9") {
		t.Fatalf("queries = %q, want one for acme/r#7 only", queries)
	}
	for i, want := range []int{1, 0} {
		tr := d.records[i].Trial
		if tr == nil || tr.Landed != landedMerged || tr.Rounds != want || tr.SettledAt == nil {
			t.Errorf("record %d trial = %+v, want merged with %d rounds", i, tr, want)
		}
	}
	if d.records[2].Trial != nil {
		t.Errorf("review record got a landing check: %+v", *d.records[2].Trial)
	}
	var saved []Record
	data, err := os.ReadFile(filepath.Join(d.o().StateDir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 3 || saved[0].Trial == nil || saved[0].Trial.Landed != landedMerged {
		t.Errorf("state file doesn't hold the settled check: %s", data)
	}

	// Within the hour, nothing is asked, even with a new pending run.
	d.records = append(d.records, Record{Task: TaskIssue, Ref: "acme/r#3", Repo: "acme/r", Num: 3, Arm: armRipwire, StartedAt: start, ExitCode: &done})
	d.settleTrialAt(context.Background(), now.Add(trialSettleEvery-time.Second))
	if len(queries) != 1 {
		t.Errorf("asked again within %v: %q", trialSettleEvery, queries[1:])
	}
	d.ghQuery = func(_ context.Context, q string, _ any) error {
		queries = append(queries, q)
		return errors.New("offline")
	}
	d.settleTrialAt(context.Background(), now.Add(trialSettleEvery))
	if len(queries) != 2 || !strings.Contains(queries[1], "issueOrPullRequest(number: 3)") {
		t.Errorf("after the hour, queries = %q, want one more for acme/r#3", queries)
	}
	if d.records[3].Trial != nil {
		t.Errorf("an unanswered run changed: %+v", *d.records[3].Trial)
	}
}

// Nothing pending: GitHub isn't asked.
func TestSettleTrialAtNothingPending(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	if !d.owns() {
		t.Fatal("test dispatcher doesn't own the hub")
	}
	d.records = []Record{{Task: TaskReview, Ref: "acme/r#9", Arm: armControl}}
	d.ghQuery = func(_ context.Context, q string, _ any) error {
		t.Errorf("asked GitHub: %s", q)
		return nil
	}
	d.settleTrialAt(context.Background(), time.Now())
}
