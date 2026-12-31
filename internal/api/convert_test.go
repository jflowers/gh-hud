package api

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

var (
	timeType  = reflect.TypeFor[time.Time]()
	durType   = reflect.TypeFor[time.Duration]()
	errorType = reflect.TypeFor[error]()
)

// filler sets every exported field of a value to a distinct non-zero
// value, recursively, so a round trip that drops any field shows up.
type filler struct{ n int }

func (f *filler) next() int { f.n++; return f.n }

func (f *filler) fill(v reflect.Value, path string, t *testing.T) {
	switch {
	case v.Type() == timeType:
		// UTC and whole microseconds: what the wire gives back.
		v.Set(reflect.ValueOf(time.Date(2026, 1, 1, 0, 0, f.next(), 0, time.UTC)))
		return
	case v.Type() == durType:
		v.SetInt(int64(f.next()) * int64(time.Second))
		return
	case v.Type() == errorType:
		v.Set(reflect.ValueOf(fmt.Errorf("err %d", f.next())))
		return
	case v.Type() == reflect.TypeFor[dispatch.CheckoutAction]():
		// An enum on the wire: one of its values.
		v.SetString(string(dispatch.CheckoutSave))
		return
	case v.Type() == reflect.TypeFor[dispatch.CaseActionKind]():
		// A closed enum on the wire (convert.go's kind switches): one
		// of its values.
		v.SetString(string(dispatch.CaseActionRerunWorkflow))
		return
	case v.Type() == reflect.TypeFor[epic.Outcome]():
		// An enum the reader validates (epicPlanFromPB): one of its
		// values, so the round trip carries what really crosses.
		v.SetString(string(epic.OutcomeReleased))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(fmt.Sprintf("%s-%d", path, f.next()))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64, reflect.Int32:
		v.SetInt(int64(f.next()))
	case reflect.Uint8, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(f.next() % 100))
	case reflect.Float64:
		v.SetFloat(float64(f.next()) + 0.25)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		f.fill(v.Elem(), path, t)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 2, 2)
		for i := range 2 {
			f.fill(s.Index(i), fmt.Sprintf("%s[%d]", path, i), t)
		}
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		f.fill(k, path+".key", t)
		e := reflect.New(v.Type().Elem()).Elem()
		f.fill(e, path+".val", t)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Struct:
		for i := range v.NumField() {
			sf := v.Type().Field(i)
			if !sf.IsExported() {
				continue
			}
			f.fill(v.Field(i), path+"."+sf.Name, t)
		}
	default:
		t.Fatalf("filler: %s has unhandled kind %s (%s); teach the test", path, v.Kind(), v.Type())
	}
}

func filled[T any](t *testing.T) T {
	t.Helper()
	var v T
	(&filler{}).fill(reflect.ValueOf(&v).Elem(), reflect.TypeFor[T]().Name(), t)
	return v
}

// diff names the first differing field path, for a readable failure.
func diff(a, b reflect.Value, path string) string {
	if a.Type() == errorType || (a.Kind() == reflect.Interface && !a.IsNil() && !b.IsNil()) {
		if fmt.Sprint(a.Interface()) != fmt.Sprint(b.Interface()) {
			return path
		}
		return ""
	}
	switch a.Kind() {
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			if a.IsNil() != b.IsNil() {
				return path
			}
			return ""
		}
		return diff(a.Elem(), b.Elem(), path)
	case reflect.Struct:
		if a.Type() == timeType {
			if !a.Interface().(time.Time).Equal(b.Interface().(time.Time)) {
				return path
			}
			return ""
		}
		for i := range a.NumField() {
			if !a.Type().Field(i).IsExported() {
				continue
			}
			if d := diff(a.Field(i), b.Field(i), path+"."+a.Type().Field(i).Name); d != "" {
				return d
			}
		}
		return ""
	case reflect.Slice:
		if a.Len() != b.Len() {
			return fmt.Sprintf("%s (len %d vs %d)", path, a.Len(), b.Len())
		}
		for i := range a.Len() {
			if d := diff(a.Index(i), b.Index(i), fmt.Sprintf("%s[%d]", path, i)); d != "" {
				return d
			}
		}
		return ""
	case reflect.Map:
		if a.Len() != b.Len() {
			return path + " (size)"
		}
		for _, k := range a.MapKeys() {
			bv := b.MapIndex(k)
			if !bv.IsValid() {
				return fmt.Sprintf("%s[%v] missing", path, k)
			}
			if d := diff(a.MapIndex(k), bv, fmt.Sprintf("%s[%v]", path, k)); d != "" {
				return d
			}
		}
		return ""
	}
	if !reflect.DeepEqual(a.Interface(), b.Interface()) {
		return fmt.Sprintf("%s (%v vs %v)", path, a.Interface(), b.Interface())
	}
	return ""
}

// roundTrip also pushes the wire value through proto marshaling, so the
// test covers what a client really receives.
func roundTrip[T any, P proto.Message](t *testing.T, to func(T) P, from func(P) T) {
	t.Helper()
	in := filled[T](t)
	p := to(in)
	b, err := proto.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	p2 := p.ProtoReflect().New().Interface().(P)
	if err := proto.Unmarshal(b, p2); err != nil {
		t.Fatal(err)
	}
	out := from(p2)
	if d := diff(reflect.ValueOf(in), reflect.ValueOf(out), reflect.TypeFor[T]().Name()); d != "" {
		t.Errorf("%s does not survive the wire: %s\nmap it in convert.go (and proto/ghhud/v1/hub.proto, then make proto)",
			reflect.TypeFor[T]().Name(), d)
	}
}

func TestRoundTrip(t *testing.T) {
	t.Run("Snapshot", func(t *testing.T) { roundTrip(t, SnapshotToPB, SnapshotFromPB) })
	t.Run("Event", func(t *testing.T) { roundTrip(t, EventToPB, EventFromPB) })
	t.Run("MenuChoice", func(t *testing.T) { roundTrip(t, menuChoiceToPB, menuChoiceFromPB) })
	t.Run("DecisionLogEntry", func(t *testing.T) { roundTrip(t, DecisionLogEntryToPB, DecisionLogEntryFromPB) })
	t.Run("ProposalSnapshot", func(t *testing.T) { roundTrip(t, ProposalSnapshotToPB, ProposalSnapshotFromPB) })
	t.Run("Opinion", func(t *testing.T) { roundTrip(t, OpinionToPB, OpinionFromPB) })
	t.Run("Filter", func(t *testing.T) { roundTrip(t, FilterToPB, FilterFromPB) })
}

// TestZeroValuesStayZero checks that empty state is not invented on the
// way back (nil stays nil, zero times stay zero).
func TestZeroValuesStayZero(t *testing.T) {
	if got := SnapshotFromPB(SnapshotToPB(hub.Snapshot{})); !reflect.DeepEqual(got, hub.Snapshot{}) {
		t.Errorf("empty snapshot came back as %+v", got)
	}
	// A fetched item that was never asked about keeps its nil ReviewAsk.
	// The reflection filler always allocs pointers, so this is the seam
	// that catches a conversion inventing an ask on the way back.
	s := hub.Snapshot{Res: &model.FetchResult{User: "me", Items: []model.Item{
		{Kind: model.KindPR, URL: "https://example.test/p/1"},
	}}}
	back := SnapshotFromPB(SnapshotToPB(s))
	if back.Res == nil || len(back.Res.Items) != 1 {
		t.Fatalf("snapshot lost its items: %+v", back.Res)
	}
	if back.Res.Items[0].ReviewAsk != nil {
		t.Errorf("nil review ask came back as %+v", back.Res.Items[0].ReviewAsk)
	}
	if got := ItemFromPB(ItemToPB(model.Item{Kind: model.KindPR})); got.ReviewAsk != nil {
		t.Errorf("nil review ask came back as %+v", got.ReviewAsk)
	}
	r := RunFromPB(RunToPB(dispatch.Run{}))
	if r.FinishedAt != nil || !r.StartedAt.IsZero() {
		t.Errorf("zero run came back as %+v", r)
	}
	// The run's usage has the same nil seam: an unmeasured run must not
	// come back as a measured zero, in either direction.
	if r.Usage != nil {
		t.Errorf("nil usage came back as %+v", r.Usage)
	}
	if p := RunToPB(dispatch.Run{}); p.GetUsage() != nil {
		t.Errorf("nil usage crossed to the wire as %+v", p.GetUsage())
	}
	// An epic that never waited keeps its nil wait: an older hub omits
	// the wait fields and the convert layer must not invent them, in
	// either direction. The reflection filler can't express this seam —
	// it always allocs pointers — so it is pinned by hand (issue #1036).
	pe := epicToPB(epic.Epic{})
	if pe.GetPiecesDone() != nil || pe.GetWaitingSince() != nil || pe.GetWaitsOn() != "" {
		t.Errorf("nil wait crossed to the wire as %+v", pe)
	}
	if he := epicFromPB(pe); he.PiecesDone != nil || he.WaitingSince != nil || he.WaitsOn != "" {
		t.Errorf("nil wait came back as piecesDone %v waitsOn %q waitingSince %v",
			he.PiecesDone, he.WaitsOn, he.WaitingSince)
	}
	// A plan with no outcome comes back without one: the older hub's
	// omission decodes to the empty outcome that the epic package
	// defaults to merged, never to an invented value.
	if pp := epicPlanToPB(&epic.Plan{}); pp.GetOutcome() != "" {
		t.Errorf("empty outcome crossed to the wire as %q", pp.GetOutcome())
	}
	if p := epicPlanFromPB(&pb.EpicPlan{}); p.Outcome != "" {
		t.Errorf("empty outcome came back as %q", p.Outcome)
	}
	// An outcome the wire shouldn't carry decodes to merged — the
	// fail-safe of the absent one (FR-006) — and a valid one passes
	// through untouched.
	if p := epicPlanFromPB(&pb.EpicPlan{Outcome: "bogus"}); p.Outcome != epic.OutcomeMerged {
		t.Errorf("bogus outcome came back as %q, want merged", p.Outcome)
	}
	if p := epicPlanFromPB(&pb.EpicPlan{Outcome: "released"}); p.Outcome != epic.OutcomeReleased {
		t.Errorf("released outcome came back as %q", p.Outcome)
	}
	// A proposal's usage (supervisor-claude-backend-FR-010) shares the
	// seam: a run that said nothing stays unmeasured.
	if pr := proposalFromPB(proposalToPB(dispatch.Proposal{})); pr.Usage != nil {
		t.Errorf("nil proposal usage came back as %+v", pr.Usage)
	}
	if pbr := proposalToPB(dispatch.Proposal{}); pbr.GetUsage() != nil {
		t.Errorf("nil proposal usage crossed to the wire as %+v", pbr.GetUsage())
	}
}

// TestRunUsageRoundTrip pins the usage wire contract field by field — the
// float64 cost, the int↔int64 carries, the omitempty counters, and the
// partial flag — through a real marshal, not just the struct mapping.
func TestRunUsageRoundTrip(t *testing.T) {
	for _, in := range []dispatch.RunUsage{
		{Input: 175294, Output: 23498, Reasoning: 31322, CacheRead: 3872512, CacheWrite: 412,
			Cost: 12.5, Steps: 39, ToolCalls: 55, RipwireCalls: 3, Sessions: 4, Partial: true},
		{Input: 7, Output: 3, Sessions: 1}, // one lean assistant turn, nothing else
		{Cost: 0.25, Partial: true},        // an unpriced-model shape: cost only
	} {
		b, err := proto.Marshal(runUsageToPB(&in))
		if err != nil {
			t.Fatal(err)
		}
		p := &pb.RunUsage{}
		if err := proto.Unmarshal(b, p); err != nil {
			t.Fatal(err)
		}
		back := runUsageFromPB(p)
		if back == nil || *back != in {
			t.Errorf("RunUsage did not survive the wire: got %+v, want %+v", back, in)
		}
	}
}

// TestTrialCheckRoundTrip pins the ripwire trial check through a real
// marshal on a Run: every field non-zero, findings' zero kept apart from
// unset, and nil staying unset.
func TestTrialCheckRoundTrip(t *testing.T) {
	settled := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)
	zero, three := 0, 3
	for _, in := range []*dispatch.TrialCheck{
		{Verdict: "CHANGES_REQUESTED", Findings: &three, PR: 271, Landed: "merged", Rounds: 2, SettledAt: &settled},
		{Verdict: "APPROVED", Findings: &zero}, // a clean review: zero findings, not unknown
		{Verdict: "COMMENT"},                   // a plain comment: findings unknown
		nil,
	} {
		b, err := proto.Marshal(RunToPB(dispatch.Run{Trial: in}))
		if err != nil {
			t.Fatal(err)
		}
		p := &pb.Run{}
		if err := proto.Unmarshal(b, p); err != nil {
			t.Fatal(err)
		}
		back := RunFromPB(p).Trial
		if in == nil {
			if back != nil {
				t.Errorf("nil trial came back as %+v", *back)
			}
			continue
		}
		if back == nil {
			t.Fatalf("trial %+v came back nil", *in)
		}
		if back.Verdict != in.Verdict || back.PR != in.PR || back.Landed != in.Landed || back.Rounds != in.Rounds {
			t.Errorf("trial = %+v, want %+v", *back, *in)
		}
		if (back.Findings == nil) != (in.Findings == nil) || (in.Findings != nil && *back.Findings != *in.Findings) {
			t.Errorf("findings = %v, want %v", back.Findings, in.Findings)
		}
		if (back.SettledAt == nil) != (in.SettledAt == nil) || (in.SettledAt != nil && !back.SettledAt.Equal(*in.SettledAt)) {
			t.Errorf("settled_at = %v, want %v", back.SettledAt, in.SettledAt)
		}
	}
}

// TestRunHarnessFieldsRoundTrip pins the run-record-harness fields through
// a real marshal, each non-zero, and their absence from an older hub.
func TestRunHarnessFieldsRoundTrip(t *testing.T) {
	in := dispatch.Run{
		Harness: "lean", Model: "claude-x-1", Result: "nothing", PR: 40,
		EndHead: strings.Repeat("a", 40), Round: 3,
		DispatchCorrelation: "22222222-2222-4222-8222-222222222222",
		Epic:                "acme/app#100", Pipeline: "lean-build", Prompt: "issue.md+piece@3f2a9c1e",
		PieceVerdict: "retry", PieceVerdictWhy: "The tests timed out once.",
	}
	b, err := proto.Marshal(RunToPB(in))
	if err != nil {
		t.Fatal(err)
	}
	p := &pb.Run{}
	if err := proto.Unmarshal(b, p); err != nil {
		t.Fatal(err)
	}
	if back := RunFromPB(p); !reflect.DeepEqual(back, in) {
		t.Errorf("run did not survive the wire: got %+v, want %+v", back, in)
	}
	// An older hub sends none of them: the run reads as before.
	if back := RunFromPB(&pb.Run{Id: "x"}); back.Harness != "" || back.Result != "" || back.PR != 0 || back.Round != 0 || back.Epic != "" || back.PieceVerdict != "" {
		t.Errorf("an older hub's run = %+v", back)
	}
}

// TestConvert_Run pins the run's pipeline reason (epic-pipeline-routing)
// through a real marshal: the chosen pipeline and why it was chosen
// survive the wire, and an older hub that doesn't send the reason reads
// as none.
func TestConvert_Run(t *testing.T) {
	in := dispatch.Run{
		Epic: "acme/app#100", Pipeline: "lean-build",
		PipelineReason: "label:lean → lean-build",
	}
	b, err := proto.Marshal(RunToPB(in))
	if err != nil {
		t.Fatal(err)
	}
	p := &pb.Run{}
	if err := proto.Unmarshal(b, p); err != nil {
		t.Fatal(err)
	}
	if back := RunFromPB(p); back.Epic != in.Epic || back.Pipeline != in.Pipeline || back.PipelineReason != in.PipelineReason {
		t.Errorf("run did not survive the wire: got %q %q (%q), want %q %q (%q)",
			back.Epic, back.Pipeline, back.PipelineReason, in.Epic, in.Pipeline, in.PipelineReason)
	}
	// An older hub sends no reason: the run reads as before.
	if r := RunFromPB(&pb.Run{Id: "x"}); r.PipelineReason != "" {
		t.Errorf("an older hub's run = %+v", r)
	}
}

// TestConvert_PlanRow pins the plan row's pipeline choice
// (epic-pipeline-routing) through a real marshal: the chosen pipeline and
// why it was chosen survive the wire, and an older hub that doesn't send
// them reads as none.
func TestConvert_PlanRow(t *testing.T) {
	in := dispatch.PlanRow{
		Task: dispatch.TaskIssue, Epic: "acme/app#100",
		Pipeline: "lean-build", PipelineReason: "label:lean → lean-build",
	}
	b, err := proto.Marshal(planRowToPB(in))
	if err != nil {
		t.Fatal(err)
	}
	p := &pb.PlanRow{}
	if err := proto.Unmarshal(b, p); err != nil {
		t.Fatal(err)
	}
	back := planRowFromPB(p)
	if back.Task != in.Task || back.Epic != in.Epic || back.Pipeline != in.Pipeline || back.PipelineReason != in.PipelineReason {
		t.Errorf("plan row did not survive the wire: got %q %q %q (%q), want %q %q %q (%q)",
			back.Task, back.Epic, back.Pipeline, back.PipelineReason, in.Task, in.Epic, in.Pipeline, in.PipelineReason)
	}
	// An older hub sends neither: the row reads as before.
	if r := planRowFromPB(&pb.PlanRow{}); r.Pipeline != "" || r.PipelineReason != "" {
		t.Errorf("an older hub's plan row = %+v", r)
	}
}

// TestConvert_Epic pins the epic's label-aware pipeline choice
// (epic-pipeline-routing) through a real marshal: the labels, whether they
// were read, and the pipeline chosen from them survive the wire, and an
// older hub that doesn't send them reads as unknown labels and no choice.
func TestConvert_Epic(t *testing.T) {
	in := epic.Epic{
		Ref: "acme/app#100", Labels: []string{"lean", "full"}, LabelsKnown: true,
		Pipeline: "full-build", PipelineReason: "label:full → full-build",
	}
	b, err := proto.Marshal(epicToPB(in))
	if err != nil {
		t.Fatal(err)
	}
	p := &pb.Epic{}
	if err := proto.Unmarshal(b, p); err != nil {
		t.Fatal(err)
	}
	back := epicFromPB(p)
	if !reflect.DeepEqual(back.Labels, in.Labels) || back.LabelsKnown != in.LabelsKnown ||
		back.Pipeline != in.Pipeline || back.PipelineReason != in.PipelineReason {
		t.Errorf("epic did not survive the wire: got %v known=%t %q (%q), want %v known=%t %q (%q)",
			back.Labels, back.LabelsKnown, back.Pipeline, back.PipelineReason,
			in.Labels, in.LabelsKnown, in.Pipeline, in.PipelineReason)
	}
	// An older hub sends none of it: labels stay unread and no pipeline was
	// chosen — never invented as empty-but-known, which would read as a
	// real choice.
	if e := epicFromPB(&pb.Epic{Ref: "acme/app#100"}); len(e.Labels) != 0 || e.LabelsKnown || e.Pipeline != "" || e.PipelineReason != "" {
		t.Errorf("an older hub's epic = %+v", e)
	}
}

// TestDispatchRecordKeepsPlacement checks the part of a dispatch record
// that goes on the wire.
func TestDispatchRecordKeepsPlacement(t *testing.T) {
	in := dispatch.Record{Task: dispatch.TaskCI, Ref: "a/b#1", Workspace: "b@oak", Machine: "lap1", Runner: "herdr", Dir: "/d", PID: 9}
	out := recordFromPB(recordToPB(in))
	in.PID = 0 // not sent
	if !reflect.DeepEqual(in, out) {
		t.Errorf("record = %+v, want %+v", out, in)
	}
}

// TestReleasePlanAndCutResultKeepPlacement checks the release wire fields a
// populated plan and cut carry — the walked-back SHA with its passed-over
// commits, the temporary release branch, its cleanup error — which the
// zero-valued fixtures in release_test.go can't pin (the mappings were
// deletable with the suite green once, RunToPB dropping Arm).
func TestReleasePlanAndCutResultKeepPlacement(t *testing.T) {
	p := releases.Plan{Repo: "acme/tool", Branch: "main", Head: "2222222bbbb", SHA: "1111111aaaa",
		PassedOver: []string{"2222222: ci_checks not passed: Lint failure", "3333333: ci_checks not passed: Test failure"},
		Latest:     "v1.2.3", Tag: "v1.3.0", Suggested: "v1.3.0", Workflow: "release.yml", Ahead: 3,
		Commits: []releases.Commit{{SHA: "1111111aaaa", Subject: "feat: x", Type: "feat"}, {SHA: "2222222bbbb", Subject: "fix: y", Type: "fix", Breaking: true}},
		Checks:  []releases.Check{{Name: "tag", OK: true, Detail: "v1.3.0 after v1.2.3"}, {Name: "ci", OK: true, Detail: "nothing failed"}}}
	if back := ReleasePlanFromPB(ReleasePlanToPB(&p)); !reflect.DeepEqual(back, &p) {
		t.Errorf("plan = %+v, want %+v", back, &p)
	}
	srb, err := releases.ReleaseBranch("v1.3.0")
	if err != nil {
		t.Fatal(err)
	}
	r := releases.CutResult{Plan: &p, Ref: srb,
		CleanupErr: "couldn't delete ship/release/v1.3.0 in acme/tool (HTTP 502); delete it by hand",
		RunURL:     "https://x/runs/1", WorkflowURL: "https://x/workflows/release.yml", RunErr: "HTTP 502"}
	if back := CutResultFromPB(CutResultToPB(&r)); !reflect.DeepEqual(back, &r) {
		t.Errorf("cut = %+v, want %+v", back, &r)
	}
}

func TestSectionErrorMessage(t *testing.T) {
	s := hub.Snapshot{Res: &model.FetchResult{
		User:   "me",
		Errors: []model.SectionError{{Section: "user", Err: errors.New("boom")}},
	}}
	got := SnapshotFromPB(SnapshotToPB(s))
	if e := got.Res.Errors[0]; e.Section != "user" || e.Error() != "user: boom" {
		t.Errorf("section error = %+v", e)
	}
}

// A section its search cut short survives the trip (#184).
func TestSectionCutRoundTrip(t *testing.T) {
	cut := model.SectionCut{Section: "my-prs", Shown: 300, Total: 340}
	s := hub.Snapshot{Res: &model.FetchResult{User: "me", CutShort: []model.SectionCut{cut}}}
	got := SnapshotFromPB(SnapshotToPB(s))
	if len(got.Res.CutShort) != 1 || got.Res.CutShort[0] != cut {
		t.Errorf("cut short = %+v", got.Res.CutShort)
	}
}

// The in-flight wrap-up repos survive the trip to the apps and back
// (FR-005): a non-empty list is what crosses, so a client reading the
// snapshot can tell the Wrap Up affordance is unavailable for that repo.
func TestWrappingUpRoundTrip(t *testing.T) {
	s := hub.Snapshot{WrappingUp: []string{"acme/tool"}}
	p := SnapshotToPB(s)
	if got := p.GetWrappingUpRepos(); !reflect.DeepEqual(got, []string{"acme/tool"}) {
		t.Fatalf("on the wire: %v", got)
	}
	if back := SnapshotFromPB(p); !reflect.DeepEqual(back.WrappingUp, s.WrappingUp) {
		t.Errorf("back = %v, want %v", back.WrappingUp, s.WrappingUp)
	}

	// An empty list crosses as empty: clients see no in-flight repos.
	empty := SnapshotToPB(hub.Snapshot{})
	if got := empty.GetWrappingUpRepos(); len(got) != 0 {
		t.Errorf("empty on the wire: %v", got)
	}
	if back := SnapshotFromPB(empty); len(back.WrappingUp) != 0 {
		t.Errorf("empty back: %v", back.WrappingUp)
	}

	// A multi-element list keeps its order across the trip, so the
	// apps' disable logic can rely on position-stable data.
	many := hub.Snapshot{WrappingUp: []string{"acme/other", "acme/tool", "zero/dep"}}
	wire := SnapshotToPB(many).GetWrappingUpRepos()
	if !reflect.DeepEqual(wire, many.WrappingUp) {
		t.Fatalf("multi on the wire: %v", wire)
	}
	if back := SnapshotFromPB(SnapshotToPB(many)); !reflect.DeepEqual(back.WrappingUp, many.WrappingUp) {
		t.Errorf("multi back = %v, want %v", back.WrappingUp, many.WrappingUp)
	}
}

// A machine's prune note survives the trip to the apps and back (#86).
func TestFleetPruneNoteRoundTrip(t *testing.T) {
	in := fleet.Snapshot{Machines: []fleet.MachineStatus{
		{Name: "lap1", State: fleet.StateCurrent, Pruned: "mise prune: removed 12 versions, freed 2.7 GB"},
	}}
	pbs := fleetToPB(in)
	if got := pbs.GetMachines()[0].GetPruneNote(); got != in.Machines[0].Pruned {
		t.Fatalf("prune_note = %q", got)
	}
	if got := fleetFromPB(pbs).Machines[0].Pruned; got != in.Machines[0].Pruned {
		t.Errorf("Pruned back = %q", got)
	}
}

// A machine's fleet-ansible verdict survives the trip to the apps and
// back (jflowers/gh-hud#258).
func TestFleetAnsibleNoteRoundTrip(t *testing.T) {
	in := fleet.Snapshot{Machines: []fleet.MachineStatus{
		{Name: "lap1", State: fleet.StatePatching, Ansible: "lap1 site.yml ok; patch: ok lap1 epoch 2026-12-20"},
	}}
	pbs := fleetToPB(in)
	if got := pbs.GetMachines()[0].GetAnsibleNote(); got != in.Machines[0].Ansible {
		t.Fatalf("ansible_note = %q", got)
	}
	back := fleetFromPB(pbs).Machines[0]
	if back.Ansible != in.Machines[0].Ansible || back.State != fleet.StatePatching {
		t.Errorf("back = %s %q", back.State, back.Ansible)
	}
}

// A machine's patch state rides the wire and back, its summary with it;
// one never read stays unset (gh-hud#259).
func TestFleetPatchStateRoundTrip(t *testing.T) {
	read := time.Date(2026, 12, 20, 21, 0, 0, 0, time.UTC)
	p := fleet.PatchState{OS: "Fedora Linux 44", Pending: 12, Security: 3, MacOS: -1, Reboot: true,
		LastPatched: read.Add(-time.Hour), Epoch: "2026-12-20", Held: 2, Read: read,
		Concerns: []string{"reboot pending for 3 days"}}
	in := fleet.Snapshot{Machines: []fleet.MachineStatus{
		{Name: "lap1", Patch: p, PatchSummary: "12 pending (3 security) · reboot · patched 1h ago"},
		{Name: "lap2"},
	}}
	pbs := fleetToPB(in)
	if pbs.GetMachines()[1].GetPatch() != nil {
		t.Errorf("unread patch state went on the wire: %v", pbs.GetMachines()[1].GetPatch())
	}
	back := fleetFromPB(pbs).Machines
	if !reflect.DeepEqual(back[0].Patch, p) || back[0].PatchSummary != in.Machines[0].PatchSummary {
		t.Errorf("back = %+v %q", back[0].Patch, back[0].PatchSummary)
	}
	if !back[1].Patch.Read.IsZero() {
		t.Errorf("lap2 = %+v", back[1].Patch)
	}
}

// The kind switches are the wire's closed pairing (FR-001): a kind must
// ride to the wire and back as itself. They replaced a single map, so this
// is what keeps the two directions from drifting apart when a kind is
// added — a switch that misses one fails here.
func TestCaseActionKinds_RoundTripBothDirections(t *testing.T) {
	for _, kind := range []dispatch.CaseActionKind{
		dispatch.CaseActionRerunWorkflow,
		dispatch.CaseActionRerunCheck,
		dispatch.CaseActionReinspect,
		dispatch.CaseActionPostComment,
		dispatch.CaseActionNoopPush,
		dispatch.CaseActionDispatch,
	} {
		if back := caseActionKindFromPB(caseActionKindToPB(kind)); back != kind {
			t.Errorf("kind %q did not survive the wire round trip — came back %q; the two switches have drifted", kind, back)
		}
	}
}

// The Mac and Android apps read a drift's accepted files from the wire;
// without them they'd show a customized file as nothing at all.
func TestToolkitDriftAcceptedRoundTrip(t *testing.T) {
	in := toolkit.Snapshot{Drift: []toolkit.Drift{{
		Target: "acme/app", Status: toolkit.DriftFound,
		Stale:    []string{".opencode/agents/divisor-guard.md"},
		Accepted: []string{".opencode/agents/divisor-curator.md"},
	}}}
	p := toolkitToPB(in)
	if got := p.GetDrift()[0].GetAccepted(); !reflect.DeepEqual(got, in.Drift[0].Accepted) {
		t.Errorf("on the wire: %v", got)
	}
	if got := toolkitFromPB(p).Drift[0]; !reflect.DeepEqual(got.Accepted, in.Drift[0].Accepted) || !reflect.DeepEqual(got.Stale, in.Drift[0].Stale) {
		t.Errorf("back: %+v", got)
	}
}

// The decision log's optional pieces stay unset in both directions
// (specs/258): an entry that settled without a proposal, opinions or an
// observed outcome crosses as the same emptiness — a client reads nil as
// "nothing was recorded", never as a zero moment or an invented judgment —
// and a filter with every term open keeps its nil window edges.
func TestDecisionLogZeroValuesStayZero(t *testing.T) {
	if got := DecisionLogEntryToPB(dispatch.DecisionLogEntry{}); got.GetProposal() != nil ||
		got.GetOpinions() != nil || got.GetRunIds() != nil || got.GetObservedAt() != nil || got.GetDecidedAt() != nil {
		t.Errorf("empty entry crossed the wire as %+v", got)
	}
	if back := DecisionLogEntryFromPB(DecisionLogEntryToPB(dispatch.DecisionLogEntry{})); !reflect.DeepEqual(back, dispatch.DecisionLogEntry{}) {
		t.Errorf("empty entry came back as %+v", back)
	}
	if f := FilterFromPB(FilterToPB(dispatch.Filter{})); f.Since != nil || f.Until != nil || f.Limit != 0 || f.Offset != 0 {
		t.Errorf("empty filter came back as %+v", f)
	}
}

// A page of the decision log survives the wire whole (specs/258): the
// entries in the order the read answered — newest first — the total as it
// stood before limit and offset carved the page, and the corrupt-line
// warnings, through a real marshal; an empty page comes back empty, never
// an invented one.
func TestListDecisionsResponseRoundTrip(t *testing.T) {
	newest := filled[dispatch.DecisionLogEntry](t)
	oldest := dispatch.DecisionLogEntry{ID: "e-0002", CaseID: "shared_failure|acme/app|ci",
		DecidedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	warn := "decisions-log: skipping corrupt entry line 3: invalid decision log entry"
	p := ListDecisionsResponseToPB([]dispatch.DecisionLogEntry{newest, oldest}, 2, []string{warn})
	b, err := proto.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	p2 := &pb.ListDecisionsResponse{}
	if err := proto.Unmarshal(b, p2); err != nil {
		t.Fatal(err)
	}
	entries, total, warnings := ListDecisionsResponseFromPB(p2)
	if total != 2 {
		t.Errorf("total = %d, want 2", total)
	}
	if !reflect.DeepEqual(warnings, []string{warn}) {
		t.Errorf("warnings = %v, want [%s]", warnings, warn)
	}
	if len(entries) != 2 || entries[0].ID != newest.ID || entries[1].ID != oldest.ID {
		t.Fatalf("entries lost their newest-first order: %+v", entries)
	}
	if d := diff(reflect.ValueOf([]dispatch.DecisionLogEntry{newest, oldest}), reflect.ValueOf(entries), "entries"); d != "" {
		t.Errorf("entries did not survive the wire: %s", d)
	}
	if entries, total, warnings := ListDecisionsResponseFromPB(&pb.ListDecisionsResponse{}); entries != nil || total != 0 || warnings != nil {
		t.Errorf("empty page came back as %v, %d, %v", entries, total, warnings)
	}
}

// TestAlertRunnerUnavailableWire pins supervisor-claude-backend-FR-006's
// wire contract: the runner-unavailable alert — allocated as proto value
// 11, the next free value at implementation time, never a literal in
// hub code — crosses the wire and comes back the same Go type, so a
// client on the other end sees the alert this build raises. The generic
// AlertType conversion covers every type; this pins the new one's seat.
func TestAlertRunnerUnavailableWire(t *testing.T) {
	e := hub.Event{Kind: hub.EventAlert,
		Alert: &hub.Alert{Type: hub.AlertRunnerUnavailable, Ref: "acme/r OSV", Text: "the supervisor can't run acme/r OSV: claude isn't logged in"}}
	p := EventToPB(e)
	if got := p.GetAlert().GetType(); got != 11 {
		t.Errorf("wire type = %d, want 11 (ALERT_TYPE_RUNNER_UNAVAILABLE)", got)
	}
	back := EventFromPB(p)
	if back.Alert == nil || back.Alert.Type != hub.AlertRunnerUnavailable {
		t.Errorf("back = %+v, want the runner-unavailable alert", back.Alert)
	}
	if back.Alert.Ref != e.Alert.Ref || back.Alert.Text != e.Alert.Text {
		t.Errorf("back = %+v, want ref %q text %q", back.Alert, e.Alert.Ref, e.Alert.Text)
	}
}

// TestAlertObjectionWindowWire pins 259 FR-011's wire contract: the
// objection-window alert — allocated as proto value 12, the next free
// value at implementation time, never a literal in hub code — crosses
// the wire and comes back the same Go type, so a client on the other
// end sees the alert this build raises. The generic AlertType
// conversion covers every type; this pins the new one's seat.
func TestAlertObjectionWindowWire(t *testing.T) {
	e := hub.Event{Kind: hub.EventAlert,
		Alert: &hub.Alert{Type: hub.AlertObjectionWindow, Ref: "acme/epic#7",
			Text: "An objection window opened on acme/epic#7's plan 1a2b3c4d (acme/app): approve with gh-hud supervisor approve epicPlan|acme/app|1a2b3c4d, object with gh-hud supervisor object epicPlan|acme/app|1a2b3c4d; unopposed it applies after 4h of 08:00-20:00 counted time"}}
	p := EventToPB(e)
	if got := p.GetAlert().GetType(); got != 12 {
		t.Errorf("wire type = %d, want 12 (ALERT_TYPE_OBJECTION_WINDOW)", got)
	}
	back := EventFromPB(p)
	if back.Alert == nil || back.Alert.Type != hub.AlertObjectionWindow {
		t.Errorf("back = %+v, want the objection-window alert", back.Alert)
	}
	if back.Alert.Ref != e.Alert.Ref || back.Alert.Text != e.Alert.Text {
		t.Errorf("back = %+v, want ref %q text %q", back.Alert, e.Alert.Ref, e.Alert.Text)
	}
}

// The delegation state the snapshot carries survives the trip to the
// apps and back (specs/259, FR-024, T046): the brake that holds beside
// the open window it froze — banked count, freeze instant and the
// fallback flag whole — so a client says the brake holds and shows the
// hold without another ask. The hub vouches the brake outright, so the
// empty snapshot's wire carries it present-and-false — a running hub
// that knows the brake — and no windows at all.
func TestDelegationStateRoundTrip(t *testing.T) {
	frozen := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	w := dispatch.ObjectionWindow{
		ID: "epicPlan|acme/app|1a2b3c4d", EpicRef: "acme/app#7", Repo: "acme/app", PlanHash: "1a2b3c4d",
		OpenedAt:        time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC),
		CountedDuration: 4 * time.Hour,
		State:           dispatch.WindowStateOpen,
		TZFallbackUTC:   true,
		BankedCount:     90 * time.Minute,
		FrozenAt:        &frozen,
	}
	s := hub.Snapshot{ObjectionWindows: []dispatch.ObjectionWindow{w}, DelegationPaused: true}
	p := SnapshotToPB(s)
	if p.DelegationPause == nil || !p.GetDelegationPause() {
		t.Fatalf("brake on the wire = %v, want vouched true", p.DelegationPause)
	}
	wire := p.GetObjectionWindows()
	if len(wire) != 1 || wire[0].GetId() != w.ID || wire[0].GetState() != string(w.State) ||
		wire[0].GetFrozenAt() == nil || !wire[0].GetFrozenAt().AsTime().Equal(frozen) ||
		wire[0].GetBankedCount() == nil || wire[0].GetBankedCount().AsDuration() != w.BankedCount ||
		!wire[0].GetTzFallbackUtc() {
		t.Fatalf("window on the wire = %+v, want the hold whole", wire)
	}
	back := SnapshotFromPB(p)
	if !back.DelegationPaused {
		t.Error("brake came back lifted, want held")
	}
	if d := diff(reflect.ValueOf([]dispatch.ObjectionWindow{w}), reflect.ValueOf(back.ObjectionWindows), "ObjectionWindows"); d != "" {
		t.Errorf("windows did not survive the wire: %s", d)
	}

	// The empty snapshot's wire vouches the brake false — present, never
	// absent, is what a hub that knows the brake says — and carries no
	// windows.
	empty := SnapshotToPB(hub.Snapshot{})
	if empty.DelegationPause == nil || empty.GetDelegationPause() {
		t.Fatalf("brake on the empty wire = %v, want vouched false", empty.DelegationPause)
	}
	if windows := empty.GetObjectionWindows(); len(windows) != 0 {
		t.Errorf("windows on the empty wire = %v, want none", windows)
	}
	if back := SnapshotFromPB(empty); back.DelegationPaused || back.ObjectionWindows != nil {
		t.Errorf("empty came back paused:%t windows:%v, want running with no holds", back.DelegationPaused, back.ObjectionWindows)
	}
}
