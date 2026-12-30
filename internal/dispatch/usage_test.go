package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

// usageExport is an `opencode export` with one assistant message per
// entry of toks ({input, output, reasoning, cache read, cache write}),
// the bash commands cmds, and task calls into children (a "bg:" prefix
// marks a background one).
func usageExport(toks [][5]int64, cmds []string, children ...string) string {
	var msgs []string
	msgs = append(msgs, `{"info":{"role":"user"},"parts":[{"type":"text","text":"go"}]}`)
	for _, t := range toks {
		msgs = append(msgs, fmt.Sprintf(`{"info":{"role":"assistant","cost":0.5,"tokens":{"total":1,"input":%d,"output":%d,"reasoning":%d,"cache":{"read":%d,"write":%d}}},"parts":[{"type":"step-finish"}]}`, t[0], t[1], t[2], t[3], t[4]))
	}
	var parts []string
	for _, c := range cmds {
		parts = append(parts, fmt.Sprintf(`{"type":"tool","tool":"bash","state":{"status":"completed","input":{"command":%q}}}`, c))
	}
	for _, c := range children {
		id, bg := strings.CutPrefix(c, "bg:")
		parts = append(parts, fmt.Sprintf(`{"type":"tool","tool":"task","state":{"metadata":{"sessionId":%q,"background":%v}}}`, id, bg))
	}
	parts = append(parts, `{"type":"tool","tool":"read","state":{"input":{"filePath":"a.go"}}}`)
	msgs = append(msgs, `{"info":{"role":"assistant"},"parts":[`+strings.Join(parts, ",")+`]}`)
	return "login noise\n" + `{"info":{"id":"s"},"messages":[` + strings.Join(msgs, ",") + `]}`
}

func TestRipwireCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"ripwire .": true,
		"ripwire . --for='how does dispatch work'":                                             true,
		"/home/u/.local/share/mise/installs/github-redhat-et-ripwire/0.7.2/ripwire . --defs=X": true,
		"cd internal && ripwire . --callers=Run":                                               true,
		"RIPWIRE_CACHE_DIR=/tmp ripwire . --impact=X":                                          true,
		"ripwire --legend-seen=/x/seen . --defs=X | head -50":                                  true,
		"echo $(ripwire . --dead-code)":                                                        true,
		"git log ripwire.go":                                                                   false,
		"grep -rn ripwire .":                                                                   false,
		"mise where github:redhat-et/ripwire":                                                  false,
		"ls ~/.ripwire":                                                                        false,
	} {
		if got := ripwireCommand.MatchString(cmd); got != want {
			t.Errorf("%q: ripwire call = %v, want %v", cmd, got, want)
		}
	}
}

// TestReadUsage sums the run's session and every subagent under it,
// background ones included, reads each session once, and marks the usage
// partial when a subagent can't be read.
func TestReadUsage(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	sessions := map[string]string{
		"ses_c1": usageExport([][5]int64{{10, 1, 0, 100, 0}}, []string{"ripwire . --defs=X"}, "ses_c3", "ses_c2"),
		"ses_c2": usageExport([][5]int64{{20, 2, 0, 200, 5}}, nil),
		"ses_c3": usageExport([][5]int64{{30, 3, 1, 300, 0}}, []string{"go test ./..."}),
	}
	var read []string
	d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
		read = append(read, id)
		if out, ok := sessions[id]; ok {
			return out, nil
		}
		return "", errors.New("no session " + id)
	}
	root := usageExport([][5]int64{{100, 10, 5, 1000, 50}, {1, 1, 0, 0, 0}}, []string{"ripwire .", "git status"}, "ses_c1", "bg:ses_c2")
	u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_root", root)
	want := RunUsage{
		Input: 161, Output: 17, Reasoning: 6, CacheRead: 1600, CacheWrite: 55, Cost: 2.5,
		Steps: 9, ToolCalls: 12, RipwireCalls: 2, Sessions: 4,
	}
	if u == nil || *u != want {
		t.Fatalf("usage = %+v\nwant    %+v", u, want)
	}
	if got := strings.Join(read, ","); got != "ses_c1,ses_c2,ses_c3" {
		t.Errorf("sessions read %s, want ses_c1,ses_c2,ses_c3 once each", got)
	}
	if u.Total() != 161+17+6+1600+55 {
		t.Errorf("Total = %d", u.Total())
	}

	delete(sessions, "ses_c3")
	if u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_root", root); u == nil || !u.Partial || u.Sessions != 3 {
		t.Fatalf("unreadable subagent: usage = %+v, want partial over 3 sessions", u)
	}
	if u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_root", "not json"); u != nil {
		t.Fatalf("unparsable root: usage = %+v, want nil", u)
	}
}

// TestReadUsageSessionTree: sessions a plugin creates (uf's review
// council, #626) show in no export, only in opencode's database, so the
// walk takes sessionTree's list too: each session once, whether the tree,
// a task call or both name it, never the run's own again.
func TestReadUsageSessionTree(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	sessions := map[string]string{
		"ses_t1":  usageExport([][5]int64{{10, 1, 0, 0, 0}}, []string{"ripwire . --for=x"}),
		"ses_t2":  usageExport([][5]int64{{20, 2, 0, 0, 0}}, nil, "ses_t2a"),
		"ses_t2a": usageExport([][5]int64{{30, 3, 0, 0, 0}}, nil),
		"ses_c1":  usageExport([][5]int64{{40, 4, 0, 0, 0}}, nil),
	}
	var read []string
	d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
		read = append(read, id)
		return sessions[id], nil
	}
	var treeOf string
	d.sessionTree = func(_ context.Context, _ Machine, _, id string) ([]string, error) {
		treeOf = id
		return []string{"ses_root", "ses_t1", "ses_t2", "ses_t2a"}, nil
	}
	root := usageExport([][5]int64{{100, 10, 0, 0, 0}}, nil, "ses_c1", "ses_t2")
	u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_root", root)
	if treeOf != "ses_root" {
		t.Errorf("tree listed under %q, want the run's own session", treeOf)
	}
	if u == nil || u.Input != 200 || u.Sessions != 5 || u.RipwireCalls != 1 || u.Partial {
		t.Fatalf("usage = %+v, want 200 input over 5 sessions, 1 ripwire call, not partial", u)
	}
	if got := strings.Join(read, ","); got != "ses_c1,ses_t2,ses_t1,ses_t2a" {
		t.Errorf("sessions read %s, want ses_c1,ses_t2,ses_t1,ses_t2a once each", got)
	}

	// A tree that can't be listed still sums what the exports name.
	d.sessionTree = func(context.Context, Machine, string, string) ([]string, error) {
		return nil, errors.New("opencode db: no such command")
	}
	if u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_root", root); u == nil || !u.Partial || u.Sessions != 4 {
		t.Fatalf("unlisted tree: usage = %+v, want partial over 4 sessions", u)
	}
}

func TestParseSessionTree(t *testing.T) {
	for _, tc := range []struct {
		out     string
		want    string
		wantErr bool
	}{
		{out: "", want: ""},
		{out: "\n", want: ""},
		{out: "[]", want: ""},
		{out: "noise\n[{\"id\":\"ses_a\"},{\"id\":\"ses_b\"},{\"id\":\"\"}]", want: "ses_a,ses_b"},
		{out: "Error: no such table: session", wantErr: true},
		{out: "[{\"id\":", wantErr: true},
	} {
		got, err := parseSessionTree(tc.out)
		if (err != nil) != tc.wantErr || strings.Join(got, ",") != tc.want {
			t.Errorf("parseSessionTree(%q) = %v, %v; want %q (error %v)", tc.out, got, err, tc.want, tc.wantErr)
		}
	}
}

// TestSessionTreeRejectsBadID: the id goes into SQL, so anything but a
// session id's shape is refused before opencode runs.
func TestSessionTreeRejectsBadID(t *testing.T) {
	for _, id := range []string{"", "ses_x' or 1=1 --", "ses_a b", "abc"} {
		if _, err := sessionTree(context.Background(), Machine{Local: true}, t.TempDir(), id); err == nil || !strings.Contains(err.Error(), "bad session id") {
			t.Errorf("sessionTree(%q) error = %v, want a bad session id", id, err)
		}
	}
}

// TestAddRefusesBadSessionID is FR-007 on the usage walk: the ids a
// session's task calls carry in metadata go into the walk's queue, so
// one outside the ses_ shape is refused there — reported in drops,
// never handed to an export — and the usage is marked partial, because
// the refused subagent's spend is not in the sums.
func TestAddRefusesBadSessionID(t *testing.T) {
	for _, c := range []struct {
		name      string
		children  []string
		want      []string
		wantDrops []string
	}{
		{"valid queued", []string{"ses_ok"}, []string{"ses_ok"}, nil},
		{"bad refused", []string{"x'; rm -rf /"}, nil, []string{`bad subagent session id "x'; rm -rf /"`}},
		{"both", []string{"bad", "ses_ok"}, []string{"ses_ok"}, []string{`bad subagent session id "bad"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			var exported []string
			d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
				exported = append(exported, id)
				return usageExport(nil, nil), nil
			}
			root := usageExport([][5]int64{{1, 1, 0, 0, 0}}, nil, c.children...)
			u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_root", root)
			if u == nil {
				t.Fatal("usage = nil, want a partial sum")
			}
			if !slices.Equal(exported, c.want) {
				t.Errorf("sessions exported %v, want %v: a refused id must never reach an export", exported, c.want)
			}
			if u.Partial != (c.wantDrops != nil) {
				t.Errorf("partial = %v, want %v: a refused subagent's spend is uncounted", u.Partial, c.wantDrops != nil)
			}
			// add is the walk's queue builder; pin its two returns directly.
			children, drops, err := (&RunUsage{}).add(root)
			if err != nil {
				t.Fatalf("add: %v", err)
			}
			if !slices.Equal(children, c.want) {
				t.Errorf("children = %v, want %v", children, c.want)
			}
			if !slices.Equal(drops, c.wantDrops) {
				t.Errorf("drops = %v, want %v", drops, c.wantDrops)
			}
		})
	}
}

// TestReadUsageCap stops at maxUsageSessions and says the sums are low.
func TestReadUsageCap(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	n := 0
	d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
		n++
		return usageExport([][5]int64{{1, 0, 0, 0, 0}}, nil, id+"a", id+"b"), nil
	}
	u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_root", usageExport(nil, nil, "ses_x"))
	if u == nil || !u.Partial || u.Sessions != maxUsageSessions || n != maxUsageSessions-1 {
		t.Fatalf("usage = %+v after %d exports; want partial at %d sessions", u, n, maxUsageSessions)
	}
}

// TestReadOutcomeUsage: a run's outcome carries its usage.
func TestReadOutcomeUsage(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return usageExport([][5]int64{{7, 3, 0, 0, 0}}, []string{"ripwire ."}), nil
	}
	o := d.readOutcome(context.Background(), d.localMachine(), "/w", "ses_p")
	if o.usage == nil || o.usage.Input != 7 || o.usage.Output != 3 || o.usage.RipwireCalls != 1 {
		t.Fatalf("outcome usage = %+v", o.usage)
	}
}

// TestReadOutcomeUsageBudget: the usage walk is enrichment, so it runs
// inside its own slice of the finish envelope (usageContext). A walk that
// outlasts its budget degrades to Partial — the root still summed — and
// the parent envelope keeps its time for the phases after readOutcome:
// pane close, the posted-review check, the gate read, the after-run
// inspection. The root's own export must run on the parent (a must-run),
// so it survives a sleep longer than the whole walk budget.
func TestReadOutcomeUsageBudget(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.usageBudget = 20 * time.Millisecond
	d.export = func(ctx context.Context, _ Machine, _, id string) (string, error) {
		select {
		case <-time.After(50 * time.Millisecond): // slower than the walk's whole budget
			return usageExport([][5]int64{{1, 0, 0, 0, 0}}, nil, id+"a"), nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	parent, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o := d.readOutcome(parent, d.localMachine(), "/w", "ses_p")
	want := RunUsage{Input: 1, Cost: 0.5, Steps: 2, ToolCalls: 2, Sessions: 1, Partial: true}
	if o.usage == nil || *o.usage != want {
		t.Fatalf("usage = %+v, want %+v", o.usage, want)
	}
	if err := parent.Err(); err != nil {
		t.Fatalf("the usage walk spent the parent envelope: %v", err)
	}
}

// TestFinishRecordCarriesUsage: a finished run's usage reaches the
// persisted record — and survives the record's state JSON encoding, not
// just the outcome it was read into.
func TestFinishRecordCarriesUsage(t *testing.T) {
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return usageExport([][5]int64{{100, 10, 5, 1000, 50}}, []string{"ripwire ."}), nil
	}
	rec := Record{Task: TaskFeedback, Ref: "acme/r#5", Dir: work, StartedAt: time.Now().UTC(), SessionID: "ses_1", Runner: "local"}
	d.records = []Record{rec}
	code := 0
	d.finishRecord(rec, &code, false)

	got := d.snapshot()[0]
	want := RunUsage{Input: 100, Output: 10, Reasoning: 5, CacheRead: 1000, CacheWrite: 50,
		Cost: 0.5, Steps: 2, ToolCalls: 2, RipwireCalls: 1, Sessions: 1}
	if got.Usage == nil || *got.Usage != want {
		t.Fatalf("record usage = %+v, want %+v", got.Usage, want)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	var back RunUsage
	if err := json.Unmarshal(raw["usage"], &back); err != nil {
		t.Fatalf("state JSON usage field: %v", err)
	}
	if back != want {
		t.Errorf("usage did not survive state JSON: %+v, want %+v", back, want)
	}
}

// TestRereadRecordCarriesUsage: the reread path is the only delivery
// channel for a run that finished while its machine was unreachable, so
// its usage must reach the record too.
func TestRereadRecordCarriesUsage(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return usageExport([][5]int64{{30, 3, 1, 300, 0}}, []string{"go test ./..."}), nil
	}
	end := time.Now().UTC().Add(-10 * time.Minute)
	rec := Record{Runner: "herdr", Machine: "lap1", PaneID: "wD:pD", Mode: modeTUI,
		StartedAt: end.Add(-time.Hour), FinishedAt: &end, SessionID: "ses_1",
		Dir: t.TempDir(), FinishError: "ssh lap1: signal: killed"}
	d.records = []Record{rec}
	d.rereadRecord(rec, "reread|"+runID(rec))

	got := d.snapshot()[0]
	if got.Unread || got.ExitCode == nil {
		t.Fatalf("reread did not finish the record: %+v", got)
	}
	want := RunUsage{Input: 30, Output: 3, Reasoning: 1, CacheRead: 300, Cost: 0.5,
		Steps: 2, ToolCalls: 2, Sessions: 1}
	if got.Usage == nil || *got.Usage != want {
		t.Fatalf("reread usage = %+v, want %+v", got.Usage, want)
	}
}

// TestRunsCarryUsage: the run list the hub serves carries each run's
// usage with it.
func TestRunsCarryUsage(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	u := RunUsage{Input: 42, Output: 4, Cost: 0.5, Steps: 2, ToolCalls: 3, RipwireCalls: 1, Sessions: 1}
	d.records = []Record{{Task: TaskFeedback, Ref: "acme/r#5", StartedAt: time.Now().UTC(), Usage: &u}}
	runs := d.Runs(context.Background())
	if len(runs) != 1 || runs[0].Usage == nil || *runs[0].Usage != u {
		t.Fatalf("runs[0].Usage = %+v, want %+v", runs[0].Usage, u)
	}
}

// TestUsageSession_V2Exports pins task 4.1's decoder on the pinned v2
// corpus: every captured scenario sums into the same RunUsage the v1
// walk produces, the subagent tool's child session is queued while the
// question tool's never is, an id only state.input carries is not handed
// to an export, and a shape neither major claims is refused (FR-009),
// never misparsed.
func TestUsageSession_V2Exports(t *testing.T) {
	for _, c := range []struct {
		name     string
		fixture  string
		want     RunUsage
		children []string
	}{
		{"ok", "opencode-v2-export-ok.json", RunUsage{Input: 120, Output: 30, Steps: 1, Sessions: 1}, nil},
		{"provider error", "opencode-v2-export-error.json", RunUsage{Steps: 1, Sessions: 1}, nil},
		{"subagent", "opencode-v2-export-subagent.json",
			RunUsage{Input: 230, Output: 52, Steps: 3, ToolCalls: 1, Sessions: 1},
			[]string{"ses_d3c1f73d4ffe2Ro1CMxYoMMxxd"}},
		{"child", "opencode-v2-export-child.json",
			RunUsage{Input: 70, Output: 18, Steps: 2, ToolCalls: 1, Sessions: 1}, nil},
		{"cancelled question", "opencode-v2-export-question.json",
			RunUsage{Input: 90, Output: 25, Steps: 2, ToolCalls: 1, Sessions: 1}, nil},
		{"invalid child id", "opencode-v2-export-invalid-id.json",
			RunUsage{Input: 250, Output: 57, Steps: 4, ToolCalls: 2, Sessions: 1},
			[]string{"ses_d3c1f61b3ffe7H32KIHCLBr437"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := &RunUsage{}
			children, drops, err := u.add(v2ExportText(t, c.fixture))
			if err != nil {
				t.Fatalf("add(%s): %v", c.fixture, err)
			}
			if *u != c.want {
				t.Errorf("usage = %+v, want %+v", *u, c.want)
			}
			if !slices.Equal(children, c.children) {
				t.Errorf("children = %v, want %v", children, c.children)
			}
			if drops != nil {
				t.Errorf("drops = %v, want none: every id the corpus's exports carry in metadata is well-formed", drops)
			}
		})
	}
	// FR-009 through the usage path: the discriminators are shared, so
	// the shape exportedSession refuses, add refuses too — the walk never
	// sums a misparsed export.
	if _, _, err := (&RunUsage{}).add(`{"messages":[{}]}`); !errors.Is(err, errUnknownShape) {
		t.Errorf("add(unknown shape) = %v, want errUnknownShape", err)
	}
}

// TestRunUsage_V2Walk: a v2 run's usage reaches through the walk — the
// parent's export queues its subagent's session and the child's export
// sums in (its cancelled question is no subagent), a child the export
// can't read marks the sums partial, and a root in a shape neither
// decoder knows yields no usage at all.
func TestRunUsage_V2Walk(t *testing.T) {
	parent := v2ExportText(t, "opencode-v2-export-subagent.json")
	child := v2ExportText(t, "opencode-v2-export-child.json")

	t.Run("parent and child", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		var read []string
		d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
			read = append(read, id)
			if id == "ses_d3c1f73d4ffe2Ro1CMxYoMMxxd" {
				return child, nil
			}
			return "", fmt.Errorf("no session %s", id)
		}
		u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl", parent)
		want := RunUsage{Input: 300, Output: 70, Steps: 5, ToolCalls: 2, Sessions: 2}
		if u == nil || *u != want {
			t.Fatalf("usage = %+v, want %+v", u, want)
		}
		if got := strings.Join(read, ","); got != "ses_d3c1f73d4ffe2Ro1CMxYoMMxxd" {
			t.Errorf("sessions read %s, want the child once", got)
		}
	})

	t.Run("unreadable child is partial", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		d.export = func(context.Context, Machine, string, string) (string, error) {
			return "", errors.New("ssh lap1: no route to host")
		}
		u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl", parent)
		want := RunUsage{Input: 230, Output: 52, Steps: 3, ToolCalls: 1, Sessions: 1, Partial: true}
		if u == nil || *u != want {
			t.Fatalf("usage = %+v, want %+v", u, want)
		}
	})

	t.Run("unknown shape root yields no usage", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		d.export = func(context.Context, Machine, string, string) (string, error) {
			t.Error("the walk exported a session whose root didn't parse")
			return "", nil
		}
		if u := d.readUsage(context.Background(), d.localMachine(), "/w", "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl", `{"messages":[{}]}`); u != nil {
			t.Fatalf("usage = %+v, want nil from an unknown shape", u)
		}
	})
}
