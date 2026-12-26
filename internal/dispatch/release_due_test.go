package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/releases"
)

type fakeRelSrc struct {
	mu   sync.Mutex
	snap releases.Snapshot
}

func (f *fakeRelSrc) Snapshot() releases.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snap
}

// dueRepo is a repo whose release is due: 25 commits since v1.2.0, a
// feature among them.
func dueRepo() releases.Repo {
	return releases.Repo{Repo: "acme/tool", Latest: "v1.2.0", Ahead: 25, Rules: releases.DefaultRules(),
		Pending:    releases.Pending{Feats: 1, Fixes: 2, Oldest: time.Now().Add(-48 * time.Hour)},
		CompareURL: "https://github.com/acme/tool/compare/v1.2.0...main",
		LastRun:    &releases.Run{Status: "completed", Conclusion: "success"}}
}

func releaseDispatcher(t *testing.T, repos ...releases.Repo) (*Dispatcher, *fakeRelSrc) {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	src := &fakeRelSrc{snap: releases.Snapshot{Repos: repos}}
	d.SetReleases(src)
	d.updateTrain(nil)
	return d, src
}

func releaseCases(d *Dispatcher) []Case {
	var out []Case
	for _, c := range d.Cases() {
		if c.Kind == CaseReleaseDue {
			out = append(out, c)
		}
	}
	return out
}

func TestReleaseDueCase_OpensAndCloses(t *testing.T) {
	quiet := dueRepo()
	quiet.Repo, quiet.Ahead = "acme/quiet", 3
	d, src := releaseDispatcher(t, dueRepo(), quiet)
	cs := releaseCases(d)
	if len(cs) != 1 || cs[0].ID != "release_due|acme/tool|v1.2.0" || cs[0].Repo != "acme/tool" || cs[0].Check != "v1.2.0" || cs[0].Stamp != "v1.2.0" {
		t.Fatalf("cases = %+v", cs)
	}
	d.mu.Lock()
	rc := d.train.release[cs[0].ID]
	d.mu.Unlock()
	if rc.Next != "v1.3.0" || !strings.Contains(rc.Why, "25 commits (over 20)") {
		t.Errorf("case = %+v", rc)
	}

	// A new commit doesn't make a new case; a release closes it.
	more := dueRepo()
	more.Ahead = 26
	src.snap.Repos = []releases.Repo{more}
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 1 || cs[0].ID != "release_due|acme/tool|v1.2.0" {
		t.Errorf("after a commit: %+v", cs)
	}
	released := dueRepo()
	released.Latest, released.Ahead, released.Pending = "v1.3.0", 0, releases.Pending{}
	src.snap.Repos = []releases.Repo{released}
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("after the release: %+v", cs)
	}

	// No watcher, no cases.
	d.SetReleases(nil)
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("without a watcher: %+v", cs)
	}
}

func TestReleaseDueCase_Holds(t *testing.T) {
	running := dueRepo()
	running.LastRun = &releases.Run{Status: "in_progress"}
	d, _ := releaseDispatcher(t, running)
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("a release run is going: %+v", cs)
	}

	d, _ = releaseDispatcher(t, dueRepo())
	d.mu.Lock()
	d.epics = []epic.Epic{{Ref: "acme/tool#90", State: epic.StateApproved}, {Ref: "acme/other#1", State: epic.StateApproved}}
	d.mu.Unlock()
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("an epic in the repo is open: %+v", cs)
	}
	d.mu.Lock()
	d.epics[0].State = epic.StateClosed
	d.mu.Unlock()
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 1 {
		t.Errorf("the epic closed: %+v", cs)
	}
}

func TestSnoozeRelease(t *testing.T) {
	d, src := releaseDispatcher(t, dueRepo())
	now := time.Now()
	s, err := d.SnoozeRelease("acme/tool", 24*time.Hour, now)
	if err != nil || s.Latest != "v1.2.0" || !s.Until.Equal(now.Add(24*time.Hour)) {
		t.Fatalf("snooze = %+v, %v", s, err)
	}
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("snoozed at once: %+v", cs)
	}
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("snoozed through a refresh: %+v", cs)
	}

	// It lifts; then until the next release holds, and a release ends it.
	if _, err := d.SnoozeRelease("acme/tool", -1, now); err != nil {
		t.Fatal(err)
	}
	if cs := releaseCases(d); len(cs) != 1 {
		t.Errorf("lifted: %+v", cs)
	}
	if _, err := d.SnoozeRelease("acme/tool", 0, now); err != nil {
		t.Fatal(err)
	}
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("until the next release: %+v", cs)
	}
	next := dueRepo()
	next.Latest = "v1.3.0"
	src.snap.Repos = []releases.Repo{next}
	d.updateTrain(nil)
	if cs := releaseCases(d); len(cs) != 1 || cs[0].Check != "v1.3.0" {
		t.Errorf("a release ends it: %+v", cs)
	}

	// An expired snooze no longer holds.
	snaps := ReleaseSnooze{Repo: "acme/tool", Latest: "v1.3.0", Until: now.Add(-time.Minute)}
	if snaps.holds("v1.3.0", now) {
		t.Error("an expired snooze holds")
	}

	for _, c := range []struct {
		repo string
		dur  time.Duration
		want string
	}{
		{"acme/nope", time.Hour, "isn't a repo ship releases"},
		{"acme/tool", 91 * 24 * time.Hour, "at most 90d"},
	} {
		if _, err := d.SnoozeRelease(c.repo, c.dur, now); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("SnoozeRelease(%s, %v) = %v, want %q", c.repo, c.dur, err, c.want)
		}
	}
	d.SetReleases(nil)
	if _, err := d.SnoozeRelease("acme/tool", time.Hour, now); err == nil {
		t.Error("snoozed with no Releases view")
	}
}

// A snoozes file that's there but unreadable is logged, once until it's
// fixed; no file at all is the normal first run.
func TestReleaseSnoozes_Unreadable(t *testing.T) {
	d, _ := releaseDispatcher(t, dueRepo())
	var logs []string
	d.mu.Lock()
	d.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	d.mu.Unlock()
	d.updateTrain(nil)
	if len(logs) != 0 {
		t.Fatalf("no file yet: logged %q", logs)
	}

	corrupt := func() {
		t.Helper()
		if err := os.WriteFile(d.releaseSnoozesPath(), []byte(`[{"repo": "acme/`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	corrupt()
	d.updateTrain(nil)
	d.updateTrain(nil)
	bad := d.releaseSnoozesPath() + ".bad"
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "release snoozes: "+d.releaseSnoozesPath()+" doesn't parse, so none hold; kept a copy in "+bad+": ") {
		t.Fatalf("corrupt file: logged %q, want one line naming it and its copy", logs)
	}
	if cs := releaseCases(d); len(cs) != 1 {
		t.Errorf("a corrupt file holds a case: %+v", cs)
	}
	// The copy outlives the snooze that repairs the file (#567).
	wantBad := func() {
		t.Helper()
		got, err := os.ReadFile(bad)
		if err != nil || string(got) != `[{"repo": "acme/` {
			t.Errorf("%s = %q, %v; want the corrupt file's bytes", bad, got, err)
		}
	}
	wantBad()

	// The next snooze repairs it; breaking again is news again.
	if _, err := d.SnoozeRelease("acme/tool", time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	if cs := releaseCases(d); len(cs) != 0 || len(logs) != 1 {
		t.Errorf("after a snooze: cases %+v, logs %q", cs, logs)
	}
	wantBad()
	corrupt()
	d.updateTrain(nil)
	if len(logs) != 2 {
		t.Errorf("corrupt again: logged %q, want a second line", logs)
	}
}

// A snoozes file that's there but can't be read leaves nothing to copy,
// so a snooze refuses rather than write over it (#567).
func TestReleaseSnoozes_ReadFailsRefusesSnooze(t *testing.T) {
	d, _ := releaseDispatcher(t, dueRepo())
	var logs []string
	d.mu.Lock()
	d.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	d.mu.Unlock()
	path := d.releaseSnoozesPath()
	// A directory reads as an error for anyone, root included.
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	d.updateTrain(nil)
	if len(logs) != 1 || !strings.HasPrefix(logs[0], "release snoozes: can't read "+path+", so none hold and none can be set: ") {
		t.Fatalf("logged %q, want one can't-read line", logs)
	}
	if cs := releaseCases(d); len(cs) != 1 {
		t.Errorf("an unreadable file holds a case: %+v", cs)
	}

	_, err := d.SnoozeRelease("acme/tool", time.Hour, time.Now())
	if err == nil || !strings.HasPrefix(err.Error(), "can't read the snoozes, so a snooze would write over them: ") {
		t.Fatalf("SnoozeRelease = %v, want a refusal", err)
	}
	if st, err := os.Stat(path); err != nil || !st.IsDir() {
		t.Errorf("the unreadable path was replaced: %v, %v", st, err)
	}
	if _, err := os.Stat(path + ".bad"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("no bytes were read, yet %s.bad: %v", path, err)
	}
	if len(logs) != 1 {
		t.Errorf("the snooze logged again: %q", logs)
	}
}

func TestReleaseAnswer_Decision(t *testing.T) {
	c := Case{ID: "release_due|acme/tool|v1.2.0", Kind: CaseReleaseDue, Repo: "acme/tool", Check: "v1.2.0", CaseFacts: CaseFacts{Stamp: "v1.2.0"}}
	rc := releaseCase{Repo: "acme/tool", Latest: "v1.2.0", Next: "v1.3.0"}

	dec, err := releaseAnswer{Kind: "release", Tag: "v1.3.0", Summary: "two features are done"}.decision(c, rc)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Kind != DecideEscalate || dec.Summary != "Release v1.3.0 now: two features are done" || len(dec.Actions) != 1 ||
		!reflect.DeepEqual(dec.Actions[0], CaseAction{Kind: CaseActionRelease, Label: "Cut Release v1.3.0…", Repo: "acme/tool", Tag: "v1.3.0"}) {
		t.Errorf("release: %+v", dec)
	}

	dec, err = releaseAnswer{Kind: "wrap_up", Issues: []int{12, 15}, Summary: "they finish the sync feature"}.decision(c, rc)
	if err != nil {
		t.Fatal(err)
	}
	if dec.Summary != "Wrap up #12, #15 first, then release: they finish the sync feature" || len(dec.Actions) != 2 || dec.Actions[1].Tag != "v1.3.0" ||
		!strings.Contains(dec.Actions[1].Label, "anyway") {
		t.Errorf("wrap_up: %+v", dec)
	}

	for _, bad := range []releaseAnswer{
		{Kind: "release", Tag: "v1.2.0", Summary: "s"},
		{Kind: "release", Tag: "v1.1.9", Summary: "s"},
		{Kind: "release", Tag: "1.3.0", Summary: "s"},
		{Kind: "release", Tag: "v1.3", Summary: "s"},
		{Kind: "release", Tag: "v1.3.0; rm -rf", Summary: "s"},
		{Kind: "release", Tag: "v1.3.0"},
		{Kind: "release", Tag: "v1.3.0", Summary: strings.Repeat("x", 301)},
		{Kind: "wrap_up", Summary: "s"},
		{Kind: "wrap_up", Issues: []int{0}, Summary: "s"},
		{Kind: "wrap_up", Issues: make([]int, 11), Summary: "s"},
		{Kind: "cut", Tag: "v1.3.0", Summary: "s"},
	} {
		if _, err := bad.decision(c, rc); err == nil {
			t.Errorf("took %+v", bad)
		}
	}
}

func TestCaseAction_ReleaseValidates(t *testing.T) {
	ok := CaseAction{Kind: CaseActionRelease, Label: "Cut Release v1.3.0…", Repo: "acme/tool", Tag: "v1.3.0-rc.1"}
	if err := ok.Validate(nil); err != nil {
		t.Errorf("valid: %v", err)
	}
	for _, tag := range []string{"", "v1.3", "latest", "v1.3.0$(x)"} {
		a := ok
		a.Tag = tag
		if err := a.Validate(nil); err == nil {
			t.Errorf("took tag %q", tag)
		}
	}
	if ok.Tier() != TierImmediate {
		t.Error("a release action has no undo window to hold")
	}
}

// The supervisor's answer stands on the case, and the hub never runs its
// release action.
func TestRunReleaseCase(t *testing.T) {
	d, _ := releaseDispatcher(t, dueRepo())
	var brief string
	answer := func(block string) func(context.Context, string, string, string, func([]byte) error) (string, error) {
		return func(_ context.Context, _, b, _ string, check func([]byte) error) (string, error) {
			brief = b
			ev, _ := json.Marshal(map[string]any{"type": "text", "part": map[string]string{"text": "```json\n" + block + "\n```"}})
			return "log", check(ev)
		}
	}
	d.releaseAsk = answer(`{"kind": "release", "tag": "v1.3.0", "summary": "the features are done"}`)
	c := releaseCases(d)[0]
	d.mu.Lock()
	d.supRunning = map[string]bool{c.ID: true}
	rc := d.train.release[c.ID]
	d.mu.Unlock()
	d.runReleaseCase(c, rc)

	for _, want := range []string{"latest release is v1.2.0", "1 features, 2 fixes, 25 commits", "call for v1.3.0", `"kind": "wrap_up"`, "nothing you answer releases anything"} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q", want)
		}
	}
	got := releaseCases(d)
	if len(got) != 1 || got[0].Supervising || got[0].Decision == nil || got[0].Decision.Summary != "Release v1.3.0 now: the features are done" {
		t.Fatalf("case after the answer = %+v", got)
	}
	if notes := d.superviseRuns(); len(notes) == 0 || !strings.Contains(notes[0], "release due for acme/tool") {
		t.Errorf("notes = %v", notes)
	}
	if _, err := d.ExecuteCaseAction(context.Background(), got[0].ID, 0); !errors.Is(err, ErrReleaseAction) {
		t.Errorf("ExecuteCaseAction = %v, want ErrReleaseAction", err)
	}

	// No answer: an escalation that still offers the cut.
	d.releaseAsk = func(context.Context, string, string, string, func([]byte) error) (string, error) {
		return "", errors.New("timed out")
	}
	d.runReleaseCase(c, rc)
	got = releaseCases(d)
	if got[0].Decision == nil || !strings.HasPrefix(got[0].Decision.Summary, "the supervisor found no answer: timed out") ||
		got[0].Decision.Actions[0].Tag != "v1.3.0" {
		t.Errorf("no answer: %+v", got[0].Decision)
	}
}

// SnoozeRelease reads and writes the snoozes file without d.mu, so a slow
// disk doesn't stall the rest of the dispatcher, but under snoozeMu, which
// keeps one snooze's read-modify-write whole (#563). The train still takes
// each snooze at once, and a second snooze keeps the first.
func TestSnoozeRelease_FileIOOutsideMu(t *testing.T) {
	other := dueRepo()
	other.Repo = "acme/other"
	d, _ := releaseDispatcher(t, dueRepo(), other)
	var steps []string
	d.mu.Lock()
	d.snoozeIO = func(step string) {
		steps = append(steps, step)
		if !d.mu.TryLock() {
			t.Errorf("%s: d.mu is held during the file step", step)
		} else {
			d.mu.Unlock()
		}
		if d.snoozeMu.TryLock() {
			d.snoozeMu.Unlock()
			t.Errorf("%s: snoozeMu isn't held during the file step", step)
		}
	}
	d.mu.Unlock()

	now := time.Now()
	if _, err := d.SnoozeRelease("acme/tool", time.Hour, now); err != nil {
		t.Fatal(err)
	}
	if want := []string{"read", "write"}; !reflect.DeepEqual(steps, want) {
		t.Errorf("file steps = %q, want %q", steps, want)
	}
	// The train takes the snooze at once: only acme/other is still due.
	cs := releaseCases(d)
	if len(cs) != 1 || cs[0].ID != "release_due|acme/other|v1.2.0" {
		t.Errorf("cases after the snooze = %+v, want only acme/other's", cs)
	}

	// The next snooze keeps the first.
	if _, err := d.SnoozeRelease("acme/other", 0, now); err != nil {
		t.Fatal(err)
	}
	if cs := releaseCases(d); len(cs) != 0 {
		t.Errorf("cases after both snoozes = %+v, want none", cs)
	}
	data, err := os.ReadFile(d.releaseSnoozesPath())
	if err != nil {
		t.Fatal(err)
	}
	var got []ReleaseSnooze
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := []ReleaseSnooze{
		{Repo: "acme/other", Latest: "v1.2.0"},
		{Repo: "acme/tool", Latest: "v1.2.0", Until: now.Add(time.Hour)},
	}
	if len(got) != 2 || got[0] != want[0] || got[1].Repo != want[1].Repo || got[1].Latest != want[1].Latest || !got[1].Until.Equal(want[1].Until) {
		t.Errorf("snoozes file = %+v, want %+v", got, want)
	}
}
