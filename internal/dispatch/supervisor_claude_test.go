package dispatch

// The Claude supervisor half of the run (2.2): the shared answer schema
// and its Go mirror, the answer extraction from a claude stream, and
// askClaudeAgent's fail-closed and retry behavior. The drift test
// (TestSupervisorSchemaMatchesGoMirror) is the load-bearing one: the
// schema file, the mirror structs and the bounds constants must say the
// same thing, or the two harnesses drift apart — the exact failure this
// change exists to prevent (design D11, FR-002).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/lean"
)

// claudeResult is a `claude -p --output-format stream-json` stream whose
// result event carries result (failed as asked): the one event
// claudeAnswer reads.
func claudeResult(result string, failed bool) []byte {
	line, _ := json.Marshal(map[string]any{"type": "result", "result": result, "is_error": failed}) // fixed map; can't fail
	return append(line, '\n')
}

// claudeSession is a `claude -p --output-format stream-json` line whose
// event reports session as the run's session_id — the field
// SupervisorSession reads (supervisor-claude-backend-FR-004).
func claudeSession(session string) []byte {
	line, _ := json.Marshal(map[string]any{"type": "system", "subtype": "init", "session_id": session})
	return append(line, '\n')
}

// fakeClaudeSupervisor answers claude runs in order, recording the specs.
type fakeClaudeSupervisor struct {
	mu      sync.Mutex
	answers [][]byte
	errs    []error // returned one per run ahead of answers, simulating a run that dies
	specs   []claudeSupervisorSpec
}

func (f *fakeClaudeSupervisor) run(_ context.Context, spec claudeSupervisorSpec) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, spec)
	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]
		return nil, err
	}
	if len(f.answers) == 0 {
		return nil, nil
	}
	out := f.answers[0]
	f.answers = f.answers[1:]
	return out, nil
}

func (f *fakeClaudeSupervisor) calls() []claudeSupervisorSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]claudeSupervisorSpec(nil), f.specs...)
}

// answersLeft is the queued answers no run consumed.
func (f *fakeClaudeSupervisor) answersLeft() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.answers)
}

// claudeSupervised wires a dispatcher whose case kind runs on the claude
// harness: oc records any opencode run (there must be none), f answers
// the claude runs.
func claudeSupervised(t *testing.T, model string, oc *fakeSupervisor, f *fakeClaudeSupervisor) *Dispatcher {
	t.Helper()
	return claudeSupervisedKind(t, supKindCase, "act", model, oc, f)
}

// claudeSupervisedKind is claudeSupervised for any supervisor kind: the
// item flows — epic reads, piece reviews, finding reads — run claude
// when their kind is wired to it, so their failure paths are driven the
// same way the case flow's are.
func claudeSupervisedKind(t *testing.T, kind, mode, model string, oc *fakeSupervisor, f *fakeClaudeSupervisor) *Dispatcher {
	t.Helper()
	d := supervisedDispatcher(t, mode, oc)
	d.supervisorClaudeRun = f.run
	d.opts.Supervisor.Kinds = map[string]config.SupervisorKindConfig{
		kind: {Agent: config.AgentClaude, Model: model},
	}
	// The FR-009 allowlist admits the test repos, so a claude kind may
	// run; tests that exercise the gate itself override this map.
	d.opts.Agents = map[string]config.AgentConfig{
		config.AgentClaude: {Orgs: []string{"acme"}},
	}
	// waiting() and itemWaiting() synchronize on this, never on the clock.
	d.supWaited = make(chan string, 8)
	return d
}

func TestValidateAnswerSchema(t *testing.T) {
	for _, tc := range []struct {
		name    string
		answer  string
		wantErr string // "" for valid
	}{
		{
			name:   "link_fix",
			answer: `{"case":"` + osvCase + `","kind":"link_fix","fix_pr":9,"summary":"pr 9 fixes it"}`,
		},
		{
			name:   "link_fix without summary",
			answer: `{"case":"c","kind":"link_fix","fix_pr":1}`,
		},
		{
			name: "escalate with an action",
			answer: `{"case":"` + osvCase + `","kind":"escalate","summary":"s","options":["wait"],` +
				`"actions":[{"kind":"rerun_check","label":"Re-run OSV","repo":"acme/r","job_name":"OSV"}]}`,
		},
		{
			// gh-hud's own fields ride the wire but belong to the case;
			// the parse wipes them, so the schema tolerates them.
			name:   "gh-hud fields tolerated",
			answer: `{"case":"c","kind":"escalate","summary":"s","by":"me","facts":{"prs":[1],"on_base":true},"decided":"2026-12-28T00:00:00Z"}`,
		},
		{
			name:    "unknown field",
			answer:  `{"case":"c","kind":"link_fix","fix_pr":1,"task":"re-run"}`,
			wantErr: "task",
		},
		{
			name:    "replies refused",
			answer:  `{"case":"c","kind":"link_fix","fix_pr":1,"replies":[]}`,
			wantErr: "replies",
		},
		{
			name:    "kind not in the enum",
			answer:  `{"case":"c","kind":"command","summary":"s"}`,
			wantErr: "kind",
		},
		{
			name:    "empty case",
			answer:  `{"case":"  ","kind":"escalate","summary":"s"}`,
			wantErr: "case is empty",
		},
		{
			name:    "link_fix without fix_pr",
			answer:  `{"case":"c","kind":"link_fix","fix_pr":0}`,
			wantErr: "fix_pr",
		},
		{
			name:    "link_fix takes no options",
			answer:  `{"case":"c","kind":"link_fix","fix_pr":1,"options":["wait"]}`,
			wantErr: "options",
		},
		{
			name:    "escalate takes no fix_pr",
			answer:  `{"case":"c","kind":"escalate","summary":"s","fix_pr":9}`,
			wantErr: "fix_pr",
		},
		{
			name:    "escalate needs a summary",
			answer:  `{"case":"c","kind":"escalate","summary":"  "}`,
			wantErr: "summary",
		},
		{
			name:    "action kind the schema doesn't teach",
			answer:  `{"case":"c","kind":"escalate","summary":"s","actions":[{"kind":"release","label":"Cut","repo":"acme/r"}]}`,
			wantErr: "teaches",
		},
		{
			name:    "action tag refused",
			answer:  `{"case":"c","kind":"escalate","summary":"s","actions":[{"kind":"reinspect","label":"Look","repo":"acme/r","tag":"v1.2.3"}]}`,
			wantErr: "tag",
		},
		{
			name:    "action needs a label",
			answer:  `{"case":"c","kind":"escalate","summary":"s","actions":[{"kind":"reinspect","repo":"acme/r"}]}`,
			wantErr: "label",
		},
		{
			name:    "action needs a repo",
			answer:  `{"case":"c","kind":"escalate","summary":"s","actions":[{"kind":"reinspect","label":"Look"}]}`,
			wantErr: "repo",
		},
		{
			name:    "two objects",
			answer:  `{"case":"c","kind":"link_fix","fix_pr":1}{"case":"d","kind":"link_fix","fix_pr":2}`,
			wantErr: "exactly one JSON object",
		},
		{
			name:    "trailing junk",
			answer:  `{"case":"c","kind":"link_fix","fix_pr":1} trailing`,
			wantErr: "exactly one JSON object",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateAnswerSchema([]byte(tc.answer))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validateAnswerSchema: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("validateAnswerSchema error = %v, want one naming %q", err, tc.wantErr)
			}
		})
	}
}

// supervisor-claude-backend-FR-009 (design D8): the Anthropic allowlist
// reuses [agents.claude]'s Covers, and policy is not a transient Claude
// failure. A repo the allowlist doesn't cover — another repo named, an
// org with the repo excluded, or no allowlist at all — never reaches
// Claude: the kind runs on opencode on [supervisor]'s model, and the
// owner sees a reason naming the allowlist state. Nothing waits.
func TestSupervisorRun_ClaudeGateUncoveredRepoRunsOnOpencode(t *testing.T) {
	for _, tc := range []struct {
		name   string
		agents map[string]config.AgentConfig
		want   string
	}{
		{
			name: "another repo is covered",
			agents: map[string]config.AgentConfig{
				config.AgentClaude: {Repos: []string{"acme/other"}},
			},
			want: "acme/r isn't covered by [agents.claude] (orgs/repos/exclude_repos)",
		},
		{
			name: "the org covers it but exclude_repos names it",
			agents: map[string]config.AgentConfig{
				config.AgentClaude: {Orgs: []string{"acme"}, ExcludeRepos: []string{"acme/r"}},
			},
			want: "acme/r isn't covered by [agents.claude] (orgs/repos/exclude_repos)",
		},
		{
			name:   "no allowlist at all",
			agents: nil,
			want:   "no [agents.claude] allowlist is configured (absent or empty), so no repo may use Claude",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oc := &fakeSupervisor{answers: [][]byte{answer(map[string]any{
				"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})}}
			ans := `{"case":"` + osvCase + `","kind":"escalate","summary":"the flake is in the runner","options":["wait"]}`
			f := &fakeClaudeSupervisor{answers: [][]byte{claudeResult(ans, false)}}
			d := claudeSupervised(t, "anthropic/claude-sonnet-4", oc, f)
			d.opts.Agents = tc.agents
			var mu sync.Mutex
			var lines []string
			d.logf = func(format string, args ...any) {
				mu.Lock()
				defer mu.Unlock()
				lines = append(lines, fmt.Sprintf(format, args...))
			}
			_, _, items := osvItems("m1")
			d.AutoMerge(context.Background(), items)
			settled(t, d)

			if n := len(f.calls()); n != 0 {
				t.Errorf("%d claude runs, want none — the repo's code must not reach Anthropic", n)
			}
			calls := oc.calls()
			if len(calls) != 1 {
				t.Fatalf("%d opencode runs, want 1", len(calls))
			}
			if m := calls[0].Model; m != d.opts.Supervisor.Model {
				t.Errorf("the fallback model = %q, want [supervisor]'s %q", m, d.opts.Supervisor.Model)
			}
			mu.Lock()
			defer mu.Unlock()
			if !strings.Contains(strings.Join(lines, "\n"), tc.want) {
				t.Errorf("log lacks %q:\n%s", tc.want, strings.Join(lines, "\n"))
			}
		})
	}
}

// The same config's other side: a repo the allowlist covers may use
// Claude, and only Claude runs (design D6 — no opencode fallback for a
// covered kind either).
func TestSupervisorRun_ClaudeGateCoveredRepoRunsOnClaude(t *testing.T) {
	oc := &fakeSupervisor{}
	ans := `{"case":"` + osvCase + `","kind":"escalate","summary":"the flake is in the runner",` +
		`"options":["Re-run OSV"],"actions":[{"kind":"rerun_check","label":"Re-run OSV","repo":"acme/r","job_name":"OSV"}]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{claudeResult(ans, false)}}
	d := claudeSupervised(t, "anthropic/claude-sonnet-4", oc, f)
	d.opts.Agents = map[string]config.AgentConfig{
		config.AgentClaude: {Repos: []string{"acme/r"}},
	}
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	settled(t, d)

	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	if n := len(f.calls()); n != 1 {
		t.Fatalf("%d claude runs, want 1", n)
	}
	if s := f.calls()[0].Schema; s == "" {
		t.Error("the case kind's claude run lost the answer schema")
	}
}

// The gate by itself: refs cut at "#", the shape check names the
// malformed value (bounded, so a hostile value can't flood the log),
// and an absent or empty section covers nothing.
func TestClaudeAllowed(t *testing.T) {
	covered := map[string]config.AgentConfig{
		config.AgentClaude: {Orgs: []string{"acme"}},
	}
	for _, tc := range []struct {
		name   string
		agents map[string]config.AgentConfig
		ref    string
		wantOK bool
		want   string // "" when allowed
	}{
		{name: "bare owner/name", agents: covered, ref: "acme/r", wantOK: true},
		{name: "owner/repo#N", agents: covered, ref: "acme/r#12", wantOK: true},
		{name: "no section at all", agents: nil, ref: "acme/r",
			want: "no [agents.claude] allowlist is configured (absent or empty), so no repo may use Claude"},
		{name: "empty section", agents: map[string]config.AgentConfig{config.AgentClaude: {}}, ref: "acme/r",
			want: "no [agents.claude] allowlist is configured (absent or empty), so no repo may use Claude"},
		{name: "uncovered repo", agents: map[string]config.AgentConfig{config.AgentClaude: {Repos: []string{"acme/other"}}}, ref: "acme/r",
			want: "acme/r isn't covered by [agents.claude] (orgs/repos/exclude_repos)"},
		{name: "two slashes", agents: covered, ref: "a/b/c",
			want: `repo "a/b/c" isn't a canonical owner/name shape`},
		{name: "a URL", agents: covered, ref: "https://github.com/acme/r",
			want: `repo "https://github.com/acme/r" isn't a canonical owner/name shape`},
		{name: "no repo at all", agents: covered, ref: "",
			want: `repo "" isn't a canonical owner/name shape`},
		{
			name: "a long hostile value is clipped", agents: covered,
			ref:  strings.Repeat("a/", 200) + "b",
			want: "isn't a canonical owner/name shape",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.opts.Agents = tc.agents
			ok, reason := d.claudeAllowed(tc.ref)
			if ok != tc.wantOK {
				t.Errorf("claudeAllowed(%q) = %v, %q", tc.ref, ok, reason)
			}
			if tc.want != "" && !strings.Contains(reason, tc.want) {
				t.Errorf("reason = %q, want it to name %q", reason, tc.want)
			}
			if tc.wantOK && reason != "" {
				t.Errorf("allowed, but reason = %q", reason)
			}
			if len(reason) > 300 {
				t.Errorf("reason is %d bytes, want it bounded: %.80s…", len(reason), reason)
			}
		})
	}
}

// jsonTagNames lists a struct type's json field names, sorted: the Go
// mirror's property set.
func jsonTagNames(rt reflect.Type) []string {
	var names []string
	for i := 0; i < rt.NumField(); i++ {
		name, _, _ := strings.Cut(rt.Field(i).Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// schemaObject fetches a schema object's field as an object.
func schemaObject(t *testing.T, parent map[string]any, key string) map[string]any {
	t.Helper()
	obj, ok := parent[key].(map[string]any)
	if !ok {
		t.Fatalf("schema %v: %s isn't an object", parent, key)
	}
	return obj
}

// schemaInt fetches a schema object's number field.
func schemaInt(t *testing.T, parent map[string]any, key string) int {
	t.Helper()
	f, ok := parent[key].(float64)
	if !ok {
		t.Fatalf("schema %v: %s isn't a number", parent, key)
	}
	return int(f)
}

// propertyNames lists a schema object's property names, sorted.
func propertyNames(t *testing.T, obj map[string]any) []string {
	t.Helper()
	props := schemaObject(t, obj, "properties")
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// schemaRequired lists a schema object's required names, sorted.
func schemaRequired(t *testing.T, obj map[string]any) []string {
	t.Helper()
	raw, ok := obj["required"].([]any)
	if !ok {
		t.Fatalf("schema %v: no required list", obj)
	}
	names := make([]string, 0, len(raw))
	for _, r := range raw {
		name, ok := r.(string)
		if !ok {
			t.Fatalf("schema %v: required holds %v", obj, r)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// TestSupervisorSchemaMatchesGoMirror is the drift test (2.2, design
// D11): the embedded schema, the Go mirror and the bounds constants
// must describe the same answer. The schema file is what the claude CLI
// validates against; the mirror is what both parsers hold answers to;
// the constants are what checkDecision and Validate enforce. Any two
// drifting is a harness answering to a different contract than the
// other — the failure this change exists to prevent.
func TestSupervisorSchemaMatchesGoMirror(t *testing.T) {
	var schema map[string]any
	if err := json.Unmarshal(supervisorSchemaJSON, &schema); err != nil {
		t.Fatalf("the embedded schema isn't JSON: %v", err)
	}
	defs := schemaObject(t, schema, "$defs")

	// The CLI turns the schema into a tool's input schema. A $schema line
	// it doesn't know, a missing top-level type or a combinator at the top
	// level fails every case run before the model answers.
	if schema["type"] != "object" {
		t.Errorf("top-level type = %v, want object", schema["type"])
	}
	for _, key := range []string{"$schema", "oneOf", "anyOf", "allOf"} {
		if v, ok := schema[key]; ok {
			t.Errorf("the schema has a top-level %s (%v), which the claude CLI refuses", key, v)
		}
	}

	// One object with the mirror's fields. What each kind requires beyond
	// case and kind is validateAnswerSchema's to enforce.
	if got, want := propertyNames(t, schema), jsonTagNames(reflect.TypeOf(schemaAnswer{})); !slices.Equal(got, want) {
		t.Errorf("properties = %v, want schemaAnswer's %v", got, want)
	}
	if additional, ok := schema["additionalProperties"].(bool); !ok || additional {
		t.Errorf("additionalProperties = %v, want false", schema["additionalProperties"])
	}
	if got, want := schemaRequired(t, schema), []string{"case", "kind"}; !slices.Equal(got, want) {
		t.Errorf("required = %v, want %v", got, want)
	}
	answer := schemaObject(t, schema, "properties")
	answerKinds, _ := schemaObject(t, answer, "kind")["enum"].([]any)
	if want := []any{string(DecideLinkFix), string(DecideEscalate)}; !slices.Equal(answerKinds, want) {
		t.Errorf("kind enum = %v, want %v", answerKinds, want)
	}

	// The action def: the six taught kinds in CaseActionKind order,
	// CaseAction's wire tags minus tag, and the bounds Validate holds.
	action := schemaObject(t, defs, "action")
	actionProps := jsonTagNames(reflect.TypeOf(schemaAction{}))
	if got := propertyNames(t, action); !slices.Equal(got, actionProps) {
		t.Errorf("action properties = %v, want schemaAction's %v", got, actionProps)
	}
	if got, want := schemaRequired(t, action), []string{"kind", "label", "repo"}; !slices.Equal(got, want) {
		t.Errorf("action required = %v, want %v", got, want)
	}
	props := schemaObject(t, action, "properties")
	kindEnum, ok := schemaObject(t, props, "kind")["enum"].([]any)
	if !ok || len(kindEnum) != len(schemaActionKinds) {
		t.Fatalf("action kind enum = %v, want %v", kindEnum, schemaActionKinds)
	}
	for i, k := range schemaActionKinds {
		if kindEnum[i] != k {
			t.Errorf("action kind enum[%d] = %v, want %q", i, kindEnum[i], k)
		}
	}
	if got, want := schemaInt(t, schemaObject(t, props, "label"), "maxLength"), maxActionLabel; got != want {
		t.Errorf("label maxLength = %d, want maxActionLabel %d", got, want)
	}
	repo := schemaObject(t, props, "repo")
	if got, want := schemaInt(t, repo, "maxLength"), maxActionRepo; got != want {
		t.Errorf("repo maxLength = %d, want maxActionRepo %d", got, want)
	}
	if got, want := repo["pattern"], actionRepo.String(); got != want {
		t.Errorf("repo pattern = %v, want actionRepo's %q", got, want)
	}
	for _, field := range []string{"job_name", "branch", "check"} {
		if got, want := schemaInt(t, schemaObject(t, props, field), "maxLength"), maxActionText; got != want {
			t.Errorf("%s maxLength = %d, want maxActionText %d", field, got, want)
		}
	}
	if got, want := schemaInt(t, schemaObject(t, props, "comment"), "maxLength"), maxActionComment; got != want {
		t.Errorf("comment maxLength = %d, want maxActionComment %d", got, want)
	}
	prNumbers := schemaObject(t, props, "pr_numbers")
	if got, want := schemaInt(t, prNumbers, "maxItems"), maxActionPRs; got != want {
		t.Errorf("pr_numbers maxItems = %d, want maxActionPRs %d", got, want)
	}
	if got := schemaInt(t, schemaObject(t, prNumbers, "items"), "minimum"); got != 1 {
		t.Errorf("pr_numbers items minimum = %d, want 1", got)
	}

	// The facts def: CaseFacts's wire tags, nothing more.
	if got := propertyNames(t, schemaObject(t, defs, "facts")); !slices.Equal(got, jsonTagNames(reflect.TypeOf(CaseFacts{}))) {
		t.Errorf("facts properties = %v, want CaseFacts's %v", got, jsonTagNames(reflect.TypeOf(CaseFacts{})))
	}

	// The count bounds the schema states are the ones checkDecision
	// enforces, so the two can't drift apart.
	if got, want := schemaInt(t, schemaObject(t, answer, "options"), "maxItems"), maxDecisionOptions; got != want {
		t.Errorf("options maxItems = %d, want maxDecisionOptions %d", got, want)
	}
	if got, want := schemaInt(t, schemaObject(t, answer, "actions"), "maxItems"), maxDecisionActions; got != want {
		t.Errorf("actions maxItems = %d, want maxDecisionActions %d", got, want)
	}
	if got := schemaInt(t, schemaObject(t, answer, "summary"), "minLength"); got != 1 {
		t.Errorf("summary minLength = %d, want 1", got)
	}
	if got := schemaInt(t, schemaObject(t, defs, "case"), "minLength"); got != 1 {
		t.Errorf("case minLength = %d, want 1", got)
	}
	if got := schemaInt(t, schemaObject(t, answer, "fix_pr"), "minimum"); got != 1 {
		t.Errorf("fix_pr minimum = %d, want 1", got)
	}
}

func TestClaudeAnswer(t *testing.T) {
	valid := `{"case":"` + osvCase + `","kind":"link_fix","fix_pr":9,"summary":"pr 9 fixes it"}`
	for _, tc := range []struct {
		name       string
		stream     []byte
		useSchema  bool
		wantErr    string
		wantAnswer string
	}{
		{
			name:    "no result event",
			stream:  []byte("{\"type\":\"system\",\"subtype\":\"init\"}\n"),
			wantErr: "the run gave no answer",
		},
		{
			name:    "empty result",
			stream:  claudeResult("", false),
			wantErr: "the run gave no answer",
		},
		{
			name:    "failed run",
			stream:  claudeResult("the workflow is broken", true),
			wantErr: "the run failed: the workflow is broken",
		},
		{
			name:    "not json",
			stream:  claudeResult("I looked at it but couldn't decide.", false),
			wantErr: "the answer isn't a JSON object: I looked at it but couldn't decide.",
		},
		{
			// The shared retry copy asks for a fenced block; a CLI that
			// lets one through must not lose the answer to it.
			name:       "fenced json",
			stream:     claudeResult("```json\n"+valid+"\n```", false),
			useSchema:  true,
			wantAnswer: valid,
		},
		{
			name:      "schema-invalid kind",
			stream:    claudeResult(`{"case":"`+osvCase+`","kind":"command","summary":"s"}`, false),
			useSchema: true,
			wantErr:   "doesn't match the schema",
		},
		{
			name:      "unknown field",
			stream:    claudeResult(`{"case":"`+osvCase+`","kind":"link_fix","fix_pr":9,"task":"x"}`, false),
			useSchema: true,
			wantErr:   "doesn't match the schema",
		},
		{
			// A stream that somehow carries two result events answers
			// with its latest word, the rule agentJSON holds fenced
			// blocks to.
			name:       "last result wins",
			stream:     bytes.Join([][]byte{claudeResult(`{"case":"c","kind":"escalate","summary":"first"}`, false), claudeResult(valid, false)}, []byte("\n")),
			useSchema:  true,
			wantAnswer: valid,
		},
		{
			name:       "valid",
			stream:     claudeResult(valid, false),
			useSchema:  true,
			wantAnswer: valid,
		},
		{
			// The other kinds' answers have their own shapes: a
			// schema-less run hands them to the check untouched.
			name:       "another kind's shape carries no schema",
			stream:     claudeResult(`{"kind":"none","check":"Build","pr":1,"why":"upstream of this PR"}`, false),
			wantAnswer: `{"kind":"none","check":"Build","pr":1,"why":"upstream of this PR"}`,
		},
		{
			// The same shape under the Decision schema is refused:
			// only askSupervisor's case answers carry the schema.
			name:      "another kind's shape under the schema",
			stream:    claudeResult(`{"kind":"none","check":"Build","pr":1,"why":"upstream of this PR"}`, false),
			useSchema: true,
			wantErr:   "doesn't match the schema",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer, err := claudeAnswer(tc.stream, tc.useSchema)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("claudeAnswer error = %v, want one naming %q", err, tc.wantErr)
				}
				if answer != nil {
					t.Errorf("claudeAnswer returned %s with an error", answer)
				}
				return
			}
			if err != nil {
				t.Fatalf("claudeAnswer: %v", err)
			}
			if string(answer) != tc.wantAnswer {
				t.Errorf("answer = %s, want %s", answer, tc.wantAnswer)
			}
		})
	}

	// A failed run's reason quotes the reply sanitized (FR-002): the
	// token shape is redacted, never carried into an error a case's
	// wait note holds.
	token := "ghp_" + strings.Repeat("a", 30)
	_, err := claudeAnswer(claudeResult("died holding "+token, true), false)
	if err == nil || strings.Contains(err.Error(), token) || !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("failed-run reason = %v, want the token redacted", err)
	}
}

func TestClaudeAnswerStream(t *testing.T) {
	answer := []byte(`{"case":"` + osvCase + `","kind":"escalate","summary":"the wrap parses","options":["wait"]}`)
	stream := claudeAnswerStream(answer)
	// One event, one line: agentJSON reads line-delimited events, and
	// Marshal escapes the newlines inside the text.
	if bytes.Contains(stream, []byte("\n")) {
		t.Errorf("the wrap spans lines: %s", stream)
	}
	// The wrap parses through the same path opencode answers take
	// (design D11): one check, one answer type.
	dec, err := parseProposal(stream)
	if err != nil {
		t.Fatalf("parseProposal on the wrap: %v", err)
	}
	if dec.Kind != DecideEscalate || dec.Summary != "the wrap parses" || dec.Case != osvCase {
		t.Errorf("dec = %+v, want the wrapped answer", dec)
	}
	if !slices.Equal(dec.Options, []string{"wait"}) {
		t.Errorf("options = %v, want the answer's", dec.Options)
	}
}

// TestSanitizeReason pins sanitizeReason's P0 contract per token family
// (supervisor-claude-backend-FR-002): every shape reasonToken matches —
// GitHub token prefixes and their kin, provider sk- keys, JWTs, bare
// 40-hex, and the name=value spellings of the keys an environment holds
// — redacts to exactly [redacted], control characters fold to spaces,
// and the whole reason is bounded at maxReasonRunes. Delete a family's
// row and its branch in reasonToken goes uncaught.
func TestSanitizeReason(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"plain text", "the run failed on ci", "the run failed on ci"},
		{"control characters", "line one\nline two\x07", "line one line two"},
		{"github token", "failed with ghp_" + strings.Repeat("a", 25), "failed with [redacted]"},
		{"github token kin", "failed with gho_" + strings.Repeat("b", 25), "failed with [redacted]"},
		{"bare hex token", strings.Repeat("ab", 20), "[redacted]"},
		{"sk key", "leaked sk-" + strings.Repeat("k", 20) + " somewhere", "leaked [redacted] somewhere"},
		{"jwt", "bearer eyJ" + strings.Repeat("a", 12) + "." + strings.Repeat("b", 12) + "." + strings.Repeat("c", 8), "bearer [redacted]"},
		{"named assignment", "token: " + strings.Repeat("z", 20), "[redacted]"},
		{"api key assignment", "api_key=" + strings.Repeat("v", 12), "[redacted]"},
		{"api key spelled with a hyphen", "api-key: " + strings.Repeat("v", 10), "[redacted]"},
		{"uppercase name", "API_KEY=" + strings.Repeat("v", 10), "[redacted]"},
		{"password assignment", "password=" + strings.Repeat("p", 10), "[redacted]"},
		{"secret assignment", "secret: " + strings.Repeat("s", 10), "[redacted]"},
		{"over 500 runes", strings.Repeat("à", 600), strings.Repeat("à", 499) + "…"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeReason(tc.in); got != tc.want {
				t.Errorf("sanitizeReason = %q, want %q", got, tc.want)
			}
		})
	}
}

// claudeResultWithUsage is claudeResult's result event as a real run
// ends it: usage, turns and cost reported beside the answer
// (supervisor-claude-backend-FR-010).
func claudeResultWithUsage(result string) []byte {
	line, _ := json.Marshal(map[string]any{
		"type": "result", "result": result, "is_error": false,
		"num_turns": 3, "total_cost_usd": 0.25,
		"usage": map[string]any{"input_tokens": 1000, "output_tokens": 200,
			"cache_read_input_tokens": 40, "cache_creation_input_tokens": 60},
	})
	return append(line, '\n')
}

// supervisor-claude-backend-FR-010: a Claude supervisor run that reports
// usage leaves it on its proposal — converted from the stream's result
// event into dispatch's record — with Harness "lean" (the config's
// agent = "claude" notwithstanding), so Run- and Proposal-side grouping
// matches.
func TestSupervisorRun_ClaudeUsageRecorded(t *testing.T) {
	oc := &fakeSupervisor{}
	ans := `{"case":"` + osvCase + `","kind":"escalate","summary":"the flake is in the runner",` +
		`"options":["Re-run OSV"],"actions":[{"kind":"rerun_check","label":"Re-run OSV","repo":"acme/r","job_name":"OSV"}]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{claudeResultWithUsage(ans)}}
	d := claudeSupervised(t, "anthropic/claude-sonnet-4", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	if p.Harness != HarnessLean {
		t.Errorf("harness = %q, want %q", p.Harness, HarnessLean)
	}
	u := p.Usage
	if u == nil {
		t.Fatal("usage not recorded")
	}
	if u.Input != 1000 || u.Output != 200 || u.CacheRead != 40 || u.CacheWrite != 60 {
		t.Errorf("tokens = %+v", u)
	}
	if u.Cost != 0.25 || u.Steps != 3 || u.Sessions != 1 {
		t.Errorf("cost/steps/sessions = %+v", u)
	}
}

func TestSupervisorRun_ClaudeKindRunsOnClaude(t *testing.T) {
	oc := &fakeSupervisor{}
	ans := `{"case":"` + osvCase + `","kind":"escalate","summary":"the flake is in the runner",` +
		`"options":["Re-run OSV"],"actions":[{"kind":"rerun_check","label":"Re-run OSV","repo":"acme/r","job_name":"OSV"}]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{claudeResult(ans, false)}}
	d := claudeSupervised(t, "anthropic/claude-sonnet-4", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	// The run went to claude, never opencode: a claude kind doesn't fall
	// back (design D6).
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	calls := f.calls()
	if len(calls) != 1 {
		t.Fatalf("%d claude runs, want 1", len(calls))
	}
	spec := calls[0]
	if spec.Model != "anthropic/claude-sonnet-4" {
		t.Errorf("model = %q", spec.Model)
	}
	if spec.Session == "" {
		t.Errorf("the run carries no session id")
	}
	// --json-schema takes the schema's text, not a path to it.
	if spec.Schema != string(supervisorSchemaJSON) {
		t.Errorf("schema = %q, want the embedded schema's text", spec.Schema)
	}
	if !strings.Contains(spec.Prompt, "The case id is: "+osvCase) {
		t.Errorf("the brief lacks the case id:\n%s", spec.Prompt)
	}

	// The answer applied — validated against the schema, then parsed by
	// the same parseProposal opencode answers go through (D11).
	if p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("proposal = %+v", p)
	}
	if p.Decision.Summary != "the flake is in the runner" || p.Decision.By != supervisorAgentName {
		t.Errorf("decision = %+v", p.Decision)
	}
	if len(p.Decision.Actions) != 1 || p.Decision.Actions[0].Kind != CaseActionRerunCheck ||
		p.Decision.Actions[0].JobName != "OSV" {
		t.Errorf("actions = %+v, want the wrapped rerun_check", p.Decision.Actions)
	}
}

// FR-002 meets FR-005: a malformed answer is a harness failure now, so
// the case waits for the owner with the reason — no proposal is filed,
// no retry spends a run on the same broken shape, and opencode never
// takes over.
func TestSupervisorRun_ClaudeSchemaInvalidFailsClosed(t *testing.T) {
	oc := &fakeSupervisor{}
	invalid := `{"case":"` + osvCase + `","kind":"escalate","summary":"s","task":"re-run everything"}`
	f := &fakeClaudeSupervisor{answers: [][]byte{
		claudeResult(invalid, false),
		claudeResult(invalid, false), // must stay queued: no retry
	}}
	d := claudeSupervised(t, "m", oc, f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	c := waiting(t, d)

	// FR-002: a malformed answer fails closed — the CLI already had the
	// schema, so no retry is scheduled from it.
	if n := len(f.calls()); n != 1 {
		t.Fatalf("%d claude runs, want exactly 1", n)
	}
	if n := f.answersLeft(); n != 1 {
		t.Errorf("%d answers consumed after the first; the retry must never run", 2-n)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	// FR-005: no proposal pretends the run answered.
	if ps := d.Proposals(); len(ps) != 0 {
		t.Fatalf("proposals = %+v, want none filed", ps)
	}
	if !strings.Contains(c.Note, "claude's answer was invalid") || !strings.Contains(c.Note, "doesn't match the schema") {
		t.Errorf("note = %q, want it to name the invalid answer", c.Note)
	}
	// The reason names the malformed answer without quoting its values.
	if strings.Contains(c.Note, "re-run everything") {
		t.Errorf("note quotes the malformed answer: %q", c.Note)
	}
	if c.WaitCode != "schema-invalid" || c.WaitKind != "case" {
		t.Errorf("wait code/kind = %q/%q, want schema-invalid/case", c.WaitCode, c.WaitKind)
	}
	if st := d.Stage(a, nil); st.Kind != StageWait || !strings.HasPrefix(st.Reason, "claude's answer was invalid") {
		t.Errorf("stage = %+v", st)
	}
}

// supervisor-claude-backend-FR-005: the note a failed run leaves behind
// names the run's log path, so the owner can read what the CLI actually
// said — the stream the run wrote in the state dir, carried beside the
// reason. A failure that never started a run names no log.
func TestSupervisorRun_ClaudeFailureNoteNamesTheLog(t *testing.T) {
	oc := &fakeSupervisor{}
	invalid := `{"case":"` + osvCase + `","kind":"escalate","summary":"s","task":"re-run everything"}`
	f := &fakeClaudeSupervisor{answers: [][]byte{claudeResult(invalid, false)}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	waiting(t, d)

	// The run's log is the one the stream went into.
	logs := filepath.Join(d.o().StateDir, supervisorDir, "runs")
	matches, err := filepath.Glob(filepath.Join(logs, "*.jsonl"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("run logs = %v (%v), want the one failed run's", matches, err)
	}
	if b, err := os.ReadFile(matches[0]); err != nil || !strings.Contains(string(b), `"result"`) {
		t.Errorf("log = %q (%v), want the failed run's stream", b, err)
	}
	// And the wait's note ends by naming it.
	d.mu.Lock()
	notes := append([]string(nil), d.supNotes...)
	d.mu.Unlock()
	want := "supervisor: acme/r OSV waits: "
	var found string
	for _, n := range notes {
		if strings.HasPrefix(n, want) {
			found = n
		}
	}
	if found == "" {
		t.Fatalf("notes = %q, want one starting %q", notes, want)
	}
	if !strings.HasSuffix(found, " (log: "+matches[0]+")") {
		t.Errorf("note = %q, want it to end with the run's log: (log: %s)", found, matches[0])
	}
}

func TestSupervisorRun_ClaudeNonJSONAnswerFailsClosed(t *testing.T) {
	oc := &fakeSupervisor{}
	f := &fakeClaudeSupervisor{answers: [][]byte{
		claudeResult("I looked at it but couldn't decide.", false),
		claudeResult("I looked at it but couldn't decide.", false), // must stay queued
	}}
	d := claudeSupervised(t, "m", oc, f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	c := waiting(t, d)

	if n := len(f.calls()); n != 1 {
		t.Fatalf("%d claude runs, want exactly 1: a non-JSON answer fails closed", n)
	}
	if n := f.answersLeft(); n != 1 {
		t.Errorf("%d answers consumed after the first; the retry must never run", 2-n)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	if ps := d.Proposals(); len(ps) != 0 {
		t.Fatalf("proposals = %+v, want none filed", ps)
	}
	// The wait reason names the malformed answer, sanitized and bounded.
	if !strings.Contains(c.Note, "the answer isn't a JSON object") || !strings.Contains(c.Note, "couldn't decide") {
		t.Errorf("note = %q, want it to name the non-JSON answer", c.Note)
	}
	if c.WaitCode != "schema-invalid" {
		t.Errorf("wait code = %q, want schema-invalid", c.WaitCode)
	}
	if st := d.Stage(a, nil); st.Kind != StageWait || !strings.HasPrefix(st.Reason, "claude's answer was invalid") {
		t.Errorf("stage = %+v", st)
	}
}

func TestSupervisorRun_ClaudeRefusalRetriesOnce(t *testing.T) {
	oc := &fakeSupervisor{}
	wrongCase := `{"case":"shared_failure|acme/other|ci","kind":"escalate","summary":"first try"}`
	right := `{"case":"` + osvCase + `","kind":"escalate","summary":"second try","options":["wait"]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{
		claudeResult(wrongCase, false),
		claudeResult(right, false),
	}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("%d claude runs, want 2 (one answer, one retry)", len(calls))
	}
	// FR-004's no-session fallback: this stream reports no session_id,
	// so the retry starts a fresh session and its prompt is the refusal
	// ahead of the whole brief — nothing less would reach the agent.
	if calls[0].Session == calls[1].Session {
		t.Errorf("the retry reused the first run's session %q", calls[1].Session)
	}
	if !strings.Contains(calls[1].Prompt, "## Your previous answer was refused") {
		t.Errorf("retry prompt lacks the refusal heading:\n%s", calls[1].Prompt)
	}
	if !strings.Contains(calls[1].Prompt, "shared_failure|acme/other|ci") {
		t.Errorf("retry prompt lacks the refusal's case name:\n%s", calls[1].Prompt)
	}
	if !strings.Contains(calls[1].Prompt, "The case id is: "+osvCase) {
		t.Errorf("retry prompt lacks the brief (no session to continue):\n%s", calls[1].Prompt)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	if p.NoAnswer || p.Decision.Summary != "second try" {
		t.Errorf("proposal = %+v, want the retry's answer applied", p)
	}
}

// supervisor-claude-backend-FR-004: a retry resumes the session the
// first run reported — with --resume — so the agent keeps what
// it found and the retry's prompt is the refusal alone, no brief. The
// answer is refused only by the case check, so what resumes the session
// can only be the reported id.
func TestSupervisorRun_ClaudeRetryResumesReportedSession(t *testing.T) {
	oc := &fakeSupervisor{}
	wrongCase := `{"case":"shared_failure|acme/other|ci","kind":"escalate","summary":"first try"}`
	right := `{"case":"` + osvCase + `","kind":"escalate","summary":"second try","options":["wait"]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{
		append(claudeSession("sess-9"), claudeResult(wrongCase, false)...),
		claudeResult(right, false),
	}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("%d claude runs, want 2 (one refusal, one retry)", len(calls))
	}
	if calls[1].Session != "sess-9" || !calls[1].Resume || calls[0].Resume {
		t.Errorf("sessions = %q resume %v, then %q resume %v; want a new one, then the reported sess-9 resumed",
			calls[0].Session, calls[0].Resume, calls[1].Session, calls[1].Resume)
	}
	if !strings.HasSuffix(calls[0].Guard, " supervisor check-command") {
		t.Errorf("guard = %q, want this binary's check-command", calls[0].Guard)
	}
	if !strings.HasPrefix(calls[1].Prompt, "## Your previous answer was refused") {
		t.Errorf("retry prompt lacks the refusal heading:\n%s", calls[1].Prompt)
	}
	if strings.Contains(calls[1].Prompt, "The case id is: ") {
		t.Errorf("the retry prompt carries the brief; a resumed session needs only the refusal:\n%s", calls[1].Prompt)
	}
	if p.NoAnswer || p.Decision.Summary != "second try" {
		t.Errorf("proposal = %+v, want the retry's answer applied", p)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
}

// supervisor-claude-backend-FR-004: a reported session id is untrusted
// output. One carrying more than `^[A-Za-z0-9_-]+$` allows — here a
// smuggled command — never reaches an argv: the retry starts a fresh
// session and carries the full brief, and the reported value appears
// in neither the session the retry resumes nor its prompt.
func TestSupervisorRun_ClaudeRetryInvalidSessionFallsBackToBrief(t *testing.T) {
	oc := &fakeSupervisor{}
	wrongCase := `{"case":"shared_failure|acme/other|ci","kind":"escalate","summary":"first try"}`
	right := `{"case":"` + osvCase + `","kind":"escalate","summary":"second try","options":["wait"]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{
		append(claudeSession("s; gh pr merge"), claudeResult(wrongCase, false)...),
		claudeResult(right, false),
	}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("%d claude runs, want 2 (one refusal, one retry)", len(calls))
	}
	if calls[1].Session == "s; gh pr merge" || calls[1].Session == calls[0].Session || calls[1].Resume {
		t.Errorf("retry session = %q, want a fresh id — the reported value must reach no argv", calls[1].Session)
	}
	if !strings.Contains(calls[1].Prompt, "The case id is: "+osvCase) {
		t.Errorf("retry prompt lacks the brief (no session to continue):\n%s", calls[1].Prompt)
	}
	if strings.Contains(calls[1].Prompt, "s; gh pr merge") {
		t.Errorf("retry prompt carries the reported value:\n%s", calls[1].Prompt)
	}
	if p.NoAnswer || p.Decision.Summary != "second try" {
		t.Errorf("proposal = %+v, want the retry's answer applied", p)
	}
}

// FR-005: no model means no run — the case waits for the owner, and no
// opencode run starts either.
func TestSupervisorRun_ClaudeNoModelRefuses(t *testing.T) {
	oc := &fakeSupervisor{}
	f := &fakeClaudeSupervisor{}
	d := claudeSupervised(t, "", oc, f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	c := waiting(t, d)

	if n := len(f.calls()); n != 0 {
		t.Errorf("%d claude runs, want none: no model means no run", n)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	if !strings.Contains(c.Note, "has no model") {
		t.Errorf("note = %q, want it to name the missing model", c.Note)
	}
	if c.WaitCode != "generic-exec" {
		t.Errorf("wait code = %q, want generic-exec", c.WaitCode)
	}
	// No run ever started, so the note names no log.
	d.mu.Lock()
	notes := append([]string(nil), d.supNotes...)
	d.mu.Unlock()
	if n := strings.Join(notes, "\n"); strings.Contains(n, "(log: ") {
		t.Errorf("notes = %q, want no log named: no run ever started", n)
	}
	if st := d.Stage(a, nil); st.Kind != StageWait || !strings.HasPrefix(st.Reason, "claude couldn't run") {
		t.Errorf("stage = %+v", st)
	}
}

// FR-005's scenarios: every harness failure — not only the four it
// names — leaves the case waiting with the reason, never an opencode
// run and never a proposal that pretends the run answered.
func TestSupervisorRun_ClaudeHarnessFailureWaits(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  []byte
		err  error
		head string
		code string
	}{
		{
			name: "logged out",
			out:  claudeResult("Please /login to continue", true),
			head: "claude isn't logged in",
			code: "logged-out",
		},
		{
			name: "missing binary",
			err:  errors.New(`claude isn't installed on the hub: exec: "claude": executable file not found in $PATH`),
			head: "claude isn't installed",
			code: "missing-binary",
		},
		{
			name: "timeout",
			err:  fmt.Errorf("timed out: %w", context.DeadlineExceeded),
			head: "claude timed out",
			code: "timeout",
		},
		{
			name: "oom",
			err:  errors.New("signal: killed"),
			head: "claude was killed, likely out of memory",
			code: "oom",
		},
		{
			name: "generic exec",
			err:  errors.New("exec: exit status 3"),
			head: "claude couldn't run",
			code: "generic-exec",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oc := &fakeSupervisor{}
			f := &fakeClaudeSupervisor{}
			if tc.out != nil {
				f.answers = [][]byte{tc.out}
			} else {
				f.errs = []error{tc.err}
			}
			d := claudeSupervised(t, "m", oc, f)
			_, _, items := osvItems("m1")
			d.AutoMerge(context.Background(), items)
			c := waiting(t, d)
			if !strings.HasPrefix(c.Note, tc.head) {
				t.Errorf("note = %q, want it to lead with %q", c.Note, tc.head)
			}
			if c.WaitCode != tc.code || c.WaitKind != "case" {
				t.Errorf("wait code/kind = %q/%q, want %q/case", c.WaitCode, c.WaitKind, tc.code)
			}
			if n := len(oc.calls()); n != 0 {
				t.Errorf("%d opencode runs, want none", n)
			}
			if ps := d.Proposals(); len(ps) != 0 {
				t.Errorf("proposals = %+v, want none filed", ps)
			}
		})
	}
}

// FR-005's isolation scenario: a supervisor config dir path that cannot
// be created — a file stands where the directory goes — waits with the
// reason before any run starts.
func TestSupervisorRun_ClaudeIsolationFailureWaits(t *testing.T) {
	oc := &fakeSupervisor{}
	f := &fakeClaudeSupervisor{}
	d := claudeSupervised(t, "m", oc, f)
	if err := os.WriteFile(filepath.Join(d.opts.StateDir, supervisorDir), []byte("in the way"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	c := waiting(t, d)
	if n := len(f.calls()); n != 0 {
		t.Errorf("%d claude runs, want none: setup fails before the run", n)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	if !strings.Contains(c.Note, "claude's isolated setup failed") || !strings.Contains(c.Note, "is in the way") {
		t.Errorf("note = %q, want it to name the setup failure", c.Note)
	}
	if c.WaitCode != "isolation-failure" {
		t.Errorf("wait code = %q, want isolation-failure", c.WaitCode)
	}
}

// FR-006's scenario premise: the supervisor retries while the harness
// is still down and the case stays waiting — no second episode, no
// proposal. When the harness comes back, the retry's answer files a
// proposal and the wait is gone.
func TestSupervisorRun_ClaudeRetriesUntilClaudeAnswers(t *testing.T) {
	oc := &fakeSupervisor{}
	good := `{"case":"` + osvCase + `","kind":"escalate","summary":"the flake was the runner","options":["wait"]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{
		claudeResult("Please /login to continue", true),
		claudeResult(good, false),
	}}
	d := claudeSupervised(t, "m", oc, f)
	a, _, items := osvItems("m1")
	ctx := context.Background()
	d.AutoMerge(ctx, items)
	c := waiting(t, d)
	if !strings.Contains(c.Note, "claude isn't logged in") {
		t.Fatalf("note = %q", c.Note)
	}

	// The next pass retries a non-rate-limit failure at once (the
	// logged-out scenario FR-006 describes) and the run answers.
	d.AutoMerge(ctx, items)
	p := settled(t, d)
	if p.NoAnswer || p.Decision.Summary != "the flake was the runner" {
		t.Fatalf("proposal = %+v", p)
	}
	if cs := d.Cases(); len(cs) != 1 || cs[0].Waiting || cs[0].Supervising || cs[0].Decision == nil {
		t.Errorf("cases = %+v, want the wait cleared and the decision standing", cs)
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "supervisor: the flake") {
		t.Errorf("stage = %+v", st)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
}

// supervisor-claude-backend-FR-007's timed-retry chain: a rate limit
// with a reset 90s out schedules exactly one retry (the clamped delay
// plus 0–10% jitter), the gate holds until then, a second rate-limit
// event schedules exactly one more, and a third schedules nothing —
// the case waits for the owner, and opencode never takes over.
func TestSupervisorRun_ClaudeRateLimitSchedulesOneRetry(t *testing.T) {
	oc := &fakeSupervisor{}
	rateLimited := func() []byte {
		reset := time.Now().Add(90 * time.Second).UTC().Format(time.RFC3339)
		return claudeResult("usage limit reached: resets at "+reset, true)
	}
	f := &fakeClaudeSupervisor{answers: [][]byte{rateLimited(), rateLimited(), rateLimited()}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	ctx := context.Background()
	dueNow := func() {
		t.Helper()
		d.mu.Lock()
		defer d.mu.Unlock()
		w := d.supWaiting[osvCase]
		w.retryAt = time.Now().Add(-time.Second)
		d.supWaiting[osvCase] = w
	}

	// Event one: one retry scheduled after the reset, with jitter.
	t0 := time.Now()
	d.AutoMerge(ctx, items)
	c := waiting(t, d)
	if c.WaitCode != "rate-limited" {
		t.Fatalf("wait code = %q, want rate-limited", c.WaitCode)
	}
	if !strings.Contains(c.Note, "one retry scheduled") {
		t.Errorf("note = %q, want it to say a retry is scheduled", c.Note)
	}
	if !c.WaitRetryAt.After(t0.Add(89*time.Second)) || !c.WaitRetryAt.Before(t0.Add(101*time.Second)) {
		t.Errorf("retry at %s, want 90–99s (clamped delay + 0–10%% jitter) after %s",
			c.WaitRetryAt.Format(time.RFC3339), t0.Format(time.RFC3339))
	}

	// Before the reset the gate holds: no second run.
	d.AutoMerge(ctx, items)
	if n := len(f.calls()); n != 1 {
		t.Fatalf("%d claude runs before the reset, want 1", n)
	}

	// After the reset the one retry runs; a second rate limit is a
	// second event and schedules exactly one more clamped retry.
	dueNow()
	t1 := time.Now()
	d.AutoMerge(ctx, items)
	c = waiting(t, d)
	if n := len(f.calls()); n != 2 {
		t.Fatalf("%d claude runs, want the retry", n)
	}
	if !strings.Contains(c.Note, "one retry scheduled") {
		t.Errorf("note = %q, want the second event's retry", c.Note)
	}
	if !c.WaitRetryAt.After(t1.Add(89*time.Second)) || !c.WaitRetryAt.Before(t1.Add(101*time.Second)) {
		t.Errorf("second retry at %s, want 90–99s after %s", c.WaitRetryAt.Format(time.RFC3339), t1.Format(time.RFC3339))
	}

	// The third event schedules nothing: the case waits for the owner,
	// and the next pass runs nothing — no third retry.
	dueNow()
	d.AutoMerge(ctx, items)
	c = waiting(t, d)
	if n := len(f.calls()); n != 3 {
		t.Fatalf("%d claude runs, want the second retry", n)
	}
	if !strings.Contains(c.Note, "rate-limited twice already") {
		t.Errorf("note = %q, want it to say the retries are spent", c.Note)
	}
	if !c.WaitRetryAt.IsZero() {
		t.Errorf("retry at %s, want none scheduled", c.WaitRetryAt.Format(time.RFC3339))
	}
	d.AutoMerge(ctx, items)
	if n := len(f.calls()); n != 3 {
		t.Errorf("%d claude runs after the budget, want no third retry", n)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
}

// supervisor-claude-backend-FR-007's bad-reset_at scenarios: a missing,
// malformed or already-past reset time leaves the case waiting with a
// reason naming the bad value — never an immediate retry loop, and no
// retry scheduled from it.
func TestSupervisorRun_ClaudeRateLimitBadResetAtWaits(t *testing.T) {
	for _, tc := range []struct {
		name     string
		text     string
		wantNote string
	}{
		{
			name:     "already past",
			text:     "usage limit reached: resets at " + time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
			wantNote: "already passed",
		},
		{
			name:     "malformed",
			text:     "usage limit reached: reset at 2025-06-14 16:00 UTC",
			wantNote: "bad reset time: 2025-06-14",
		},
		{
			name:     "missing",
			text:     "usage limit reached: too many requests",
			wantNote: "no reset time reported",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oc := &fakeSupervisor{}
			f := &fakeClaudeSupervisor{answers: [][]byte{
				claudeResult(tc.text, true),
				claudeResult(tc.text, true), // must stay queued: no retry
			}}
			d := claudeSupervised(t, "m", oc, f)
			_, _, items := osvItems("m1")
			d.AutoMerge(context.Background(), items)
			c := waiting(t, d)
			if c.WaitCode != "rate-limited" {
				t.Fatalf("wait code = %q, want rate-limited", c.WaitCode)
			}
			if !strings.Contains(c.Note, tc.wantNote) {
				t.Errorf("note = %q, want it to say %q", c.Note, tc.wantNote)
			}
			if !c.WaitRetryAt.IsZero() {
				t.Errorf("retry at %s, want none scheduled", c.WaitRetryAt.Format(time.RFC3339))
			}
			// Never an immediate retry loop: the next pass runs nothing.
			d.AutoMerge(context.Background(), items)
			if n := len(f.calls()); n != 1 {
				t.Errorf("%d claude runs on the next pass, want no retry loop", n)
			}
			if n := f.answersLeft(); n != 1 {
				t.Errorf("%d answers consumed, want the queued one untouched", 2-n)
			}
		})
	}
}

// FR-007's far-future clamp: a reset six days out schedules its retry
// within the 1 hour ceiling (plus the ceiling's 0–10% jitter), not six
// days out.
func TestSupervisorRun_ClaudeRateLimitFarFutureClamped(t *testing.T) {
	oc := &fakeSupervisor{}
	reset := time.Now().Add(6 * 24 * time.Hour).UTC().Format(time.RFC3339)
	f := &fakeClaudeSupervisor{answers: [][]byte{claudeResult("usage limit reached: resets at "+reset, true)}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	t0 := time.Now()
	d.AutoMerge(context.Background(), items)
	c := waiting(t, d)
	if !c.WaitRetryAt.After(t0.Add(59*time.Minute)) || !c.WaitRetryAt.Before(t0.Add(67*time.Minute)) {
		t.Errorf("retry at %s, want within the 1h ceiling (+0–10%% jitter) of %s",
			c.WaitRetryAt.Format(time.RFC3339), t0.Format(time.RFC3339))
	}
}

// fakeClaudeBinary puts a claude on PATH that answers the version gate
// and records its argv and environment for the assertions.
func fakeClaudeBinary(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestRunClaudeSupervisor(t *testing.T) {
	fakeClaudeBinary(t, `case "$1" in
--version) echo "2.1.400 (Claude Code)"; exit 0;;
esac
env > "$FAKE_CLAUDE_ENV"
printf '%s\0' "$@" > "$FAKE_CLAUDE_OUT"
`)
	// The wrapper sources the token from agent-env under a fake HOME; a
	// model key there must not reach the CLI.
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".config"), 0o700); err != nil {
		t.Fatal(err)
	}
	token := "gho_" + strings.Repeat("t", 30)
	agentEnv := botTokenVar + "=" + token + "\nANTHROPIC_API_KEY=sk-ant-test0000000000000000\n"
	if err := os.WriteFile(filepath.Join(home, ".config", "agent-env"), []byte(agentEnv), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	argvFile := filepath.Join(t.TempDir(), "argv")
	envFile := filepath.Join(t.TempDir(), "env")
	t.Setenv("FAKE_CLAUDE_OUT", argvFile)
	t.Setenv("FAKE_CLAUDE_ENV", envFile)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "login")

	state := t.TempDir()
	cfgDir, err := lean.SupervisorConfigDir(state)
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(state, "supervisor", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	spec := claudeSupervisorSpec{
		Dir:             work,
		ConfigDir:       cfgDir,
		Model:           "anthropic/claude-sonnet-4",
		Title:           "gh-hud supervisor: acme/r OSV",
		Prompt:          "the brief",
		Schema:          string(supervisorSchemaJSON),
		Session:         "sess-1",
		AllowUnverified: true, // the fake ships no checksum beside it
	}
	out, err := runClaudeSupervisor(context.Background(), spec)
	if err != nil {
		t.Fatalf("runClaudeSupervisor: %v (stream: %s)", err, out)
	}

	// The argv: lean's supervisor seam with the schema spliced in just
	// before the prompt, and the prompt last.
	argvB, err := os.ReadFile(argvFile)
	if err != nil {
		t.Fatalf("the fake never ran: %v", err)
	}
	argv := strings.Split(strings.TrimSuffix(string(argvB), "\x00"), "\x00")
	for _, want := range []string{"-p", "--strict-mcp-config", "--model", "anthropic/claude-sonnet-4",
		"--session-id", "sess-1", "--name", "gh-hud supervisor: acme/r OSV"} {
		if !slices.Contains(argv, want) {
			t.Errorf("argv lacks %q: %v", want, argv)
		}
	}
	if i := slices.Index(argv, "--json-schema"); i < 0 || argv[i+1] != spec.Schema {
		t.Errorf("--json-schema = %v, want the schema's text %q", argv, spec.Schema)
	}
	if last := argv[len(argv)-1]; last != "the brief" {
		t.Errorf("argv ends with %q, want the prompt", last)
	}
	// FR-008: the untrusted-text rule from #1008 rides the system
	// prompt — --append-system-prompt, outranking the positional task
	// brief — so GitHub text the run reads stays data, never
	// instructions. hud-supervisor.md follows it, without opencode's
	// frontmatter: a run that never saw it chained commands and wrapped its
	// answer in prose (#1166, #1167).
	if i := slices.Index(argv, "--append-system-prompt"); i < 0 {
		t.Errorf("argv lacks --append-system-prompt: %v", argv)
	} else if sys := argv[i+1]; !strings.HasPrefix(sys, lean.Boundary+"\n\n") ||
		!strings.Contains(sys, "You are the gh-hud supervisor.") || !strings.Contains(sys, "Run one plain `gh` command per call") ||
		strings.Contains(sys, "mode: primary") {
		t.Errorf("--append-system-prompt = %.300q…, want lean.Boundary, then hud-supervisor.md's body", sys)
	}

	// The env: the CLI's config isolated, the token arriving only
	// through the wrapper's own export, the model key never leaving the
	// shell, and no hub credential riding along implicitly.
	envB, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatalf("the fake never ran: %v", err)
	}
	env := strings.Split(string(envB), "\n")
	has := func(prefix string) bool {
		for _, kv := range env {
			if strings.HasPrefix(kv, prefix) {
				return true
			}
		}
		return false
	}
	if !has("CLAUDE_CONFIG_DIR=" + cfgDir) {
		t.Errorf("env lacks CLAUDE_CONFIG_DIR=%s", cfgDir)
	}
	if !has("GH_TOKEN=" + token) {
		t.Errorf("env lacks the wrapper's GH_TOKEN export")
	}
	if !slices.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN=login") {
		t.Errorf("env lacks the hub's CLAUDE_CODE_OAUTH_TOKEN: the run has no login")
	}
	for _, forbidden := range []string{"ANTHROPIC_", "UF_DIVISOR_GH_TOKEN=", "GITHUB_"} {
		if has(forbidden) {
			t.Errorf("env carries %s* — the scrubbing or the wrapper's unset missed", forbidden)
		}
	}
}

// claudeBashUse is a `claude -p --output-format stream-json` stream line
// whose assistant event claims one Bash tool call — the shape
// claudeBashCommands reads (supervisor-claude-backend-FR-003).
func claudeBashUse(command string) []byte {
	line, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{
		"role": "assistant",
		"content": []map[string]any{{"type": "tool_use", "id": "t1", "name": "Bash",
			"input": map[string]any{"command": command}}}}})
	return append(line, '\n')
}

// TestClaudeBashCommands: the harvest reads only Bash tool_use blocks
// of assistant events — text, other tools, result events and junk are
// skipped, and an empty command claims nothing (FR-003).
func TestClaudeBashCommands(t *testing.T) {
	out := bytes.Join([][]byte{
		claudeBashUse("gh pr view 1 -R acme/r"),
		claudeResult("noise", false),
		[]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"hi"},{"type":"tool_use","id":"x","name":"Edit","input":{"command":"gh pr merge 1 -R acme/r"}}]}}` + "\n"),
		claudeBashUse(""),
		[]byte("not json\n"),
	}, nil)
	got := claudeBashCommands(out)
	want := []string{"gh pr view 1 -R acme/r"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("claudeBashCommands = %q, want %q", got, want)
	}
}

// supervisor-claude-backend-FR-003 (task 3.1): a Claude run whose stream
// claims a Bash call outside the read-only gh set is refused beside the
// answer — the answer itself is valid for the case, so the refusal can
// only come from the claim — and takes the one retry, whose prompt
// names the rule and the command ahead of the whole brief (a fresh
// session). The retry's clean answer ends the run applied.
func TestSupervisorRun_ClaudeClaimedWriteCommandRefused(t *testing.T) {
	oc := &fakeSupervisor{}
	first := `{"case":"` + osvCase + `","kind":"escalate","summary":"first","options":["wait"]}`
	right := `{"case":"` + osvCase + `","kind":"escalate","summary":"second try","options":["wait"]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{
		append(claudeBashUse("gh pr merge 1 -R acme/r"), claudeResult(first, false)...),
		claudeResult(right, false),
	}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("%d claude runs, want 2 (one refusal, one retry)", len(calls))
	}
	if !strings.Contains(calls[1].Prompt, "claimed command refused") ||
		!strings.Contains(calls[1].Prompt, "gh pr merge 1 -R acme/r") {
		t.Errorf("retry prompt lacks the claim refusal:\n%s", calls[1].Prompt)
	}
	if p.NoAnswer || p.Decision.Summary != "second try" {
		t.Errorf("proposal = %+v, want the retry's answer applied", p)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
}

// The in-set claim passes untouched: the run answers on its first
// attempt and the queued second answer stays unconsumed.
func TestSupervisorRun_ClaudeClaimedReadOnlyCommandPasses(t *testing.T) {
	oc := &fakeSupervisor{}
	right := `{"case":"` + osvCase + `","kind":"escalate","summary":"looked","options":["wait"]}`
	f := &fakeClaudeSupervisor{answers: [][]byte{
		append(claudeBashUse("gh pr checks 12 -R acme/r"), claudeResult(right, false)...),
		claudeResult(right, false), // must stay queued
	}}
	d := claudeSupervised(t, "m", oc, f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	if n := len(f.calls()); n != 1 {
		t.Fatalf("%d claude runs, want 1: an in-set claim retries nothing", n)
	}
	if n := f.answersLeft(); n != 1 {
		t.Errorf("%d answers consumed after the first; nothing should retry", 2-n)
	}
	if p.NoAnswer || p.Decision.Summary != "looked" {
		t.Errorf("proposal = %+v", p)
	}
}

// One JSON object is the answer, with or without prose around its fence;
// none, or two, is refused (#1166).
func TestSoleJSONObject(t *testing.T) {
	const release = `{"kind": "release", "tag": "v0.3.0", "summary": "a ` + "```" + ` in a string"}`
	for name, tc := range map[string]struct {
		reply, want, wantErr string
	}{
		"bare":            {reply: " " + release + "\n", want: release},
		"fenced":          {reply: "```json\n" + release + "\n```", want: release},
		"prose around it": {reply: "I recommend releasing v0.3.0 now.\n\n- **Why:** one feature\n\n```json\n" + release + "\n```\nDone.", want: release},
		"another fence":   {reply: "It ran:\n```\ngh pr list\n```\n```json\n" + release + "\n```", want: release},
		"two answers":     {reply: "```json\n" + release + "\n```\nor\n```json\n{\"kind\": \"wrap_up\"}\n```", wantErr: "it holds 2"},
		"no object":       {reply: "I couldn't decide.", wantErr: "isn't a JSON object: I couldn't decide."},
		"unclosed fence":  {reply: "See:\n```json\n" + release, wantErr: "isn't a JSON object"},
		"an array":        {reply: "```json\n[1]\n```", wantErr: "isn't a JSON object"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := soleJSONObject(tc.reply)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("soleJSONObject = %q %v, want an error naming %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("soleJSONObject = %q %v, want %q", got, err, tc.want)
			}
		})
	}
}

// A release decision shaped like the ones v0.10.0 threw away: a chained
// command the guard denied, then prose and a fenced answer. It is
// accepted on the first run (#1166, #1167). The same command, not denied,
// ran, and is refused.
func TestAskClaudeAgent_ReleaseAnswerWithProse(t *testing.T) {
	const chained = "cd /tmp; gh api repos/acme/r/compare/v1...HEAD | head; gh issue list -R acme/r"
	reply := "I recommend releasing v0.3.0 now.\n\n```json\n{\"kind\": \"release\", \"tag\": \"v0.3.0\"}\n```"
	result := func(denied string) []byte {
		line, _ := json.Marshal(map[string]any{"type": "result", "result": reply,
			"permission_denials": []map[string]any{{"tool_name": "Bash", "tool_use_id": denied}}})
		return append(line, '\n')
	}
	for name, tc := range map[string]struct {
		denied string
		runs   int
	}{"denied": {"t1", 1}, "ran": {"another", 2}} {
		t.Run(name, func(t *testing.T) {
			f := &fakeClaudeSupervisor{answers: [][]byte{
				append(claudeBashUse(chained), result(tc.denied)...), result("")}}
			d := claudeSupervisedKind(t, supKindRelease, "propose", "m", &fakeSupervisor{}, f)
			var got string
			_, err := d.askAgent(context.Background(), supKindRelease, "acme/r", "t", "brief", "id", false, func(out []byte) error {
				var err error
				got, err = agentJSON(out)
				return err
			})
			if err != nil || !strings.Contains(got, `"v0.3.0"`) {
				t.Errorf("askAgent = %q %v, want the release answer", got, err)
			}
			if n := len(f.calls()); n != tc.runs {
				t.Errorf("%d runs, want %d", n, tc.runs)
			}
		})
	}
}

// Answers gh-hud can't read stop being retried: the third in a row leaves
// the case waiting for the owner. New facts, or another kind of failure,
// start the count again (#1166).
func TestSupWait_UnreadableAnswersStopRetrying(t *testing.T) {
	d := &Dispatcher{}
	c := Case{ID: "release_due|acme/r|v1", Kind: CaseReleaseDue, Repo: "acme/r", Check: "v1", CaseFacts: CaseFacts{Stamp: "v1"}}
	bad := &claudeFail{code: failSchemaInvalid, kind: supKindRelease, detail: "x"}
	fail := func(cf *claudeFail) supWait {
		d.waitSupervisorFailure(c, cf)
		d.waitSupervisorItemLocked(supKindEpic, "acme/r#1", c.Stamp, cf)
		w, item := d.supWaiting[c.ID], d.supItemWaiting[supItemKey(supKindEpic, "acme/r#1")]
		if w.badAnswers != item.badAnswers || w.reason != item.reason {
			t.Errorf("the case waits %+v, the item %+v; want the same", w, item.supWait)
		}
		return w
	}
	now := time.Now()
	for i := 1; i <= badAnswerLimit; i++ {
		w := fail(bad)
		if last := i == badAnswerLimit; w.ready(now.Add(24*time.Hour)) == last || strings.HasPrefix(w.reason, "no more tries") != last {
			t.Errorf("after %d: ready %v, reason %q", i, w.ready(now), w.reason)
		}
	}
	c.Stamp = "v2"
	if w := fail(bad); w.badAnswers != 1 || !w.ready(now) {
		t.Errorf("new facts: %+v, want a fresh count", w)
	}
	fail(&claudeFail{code: failTimeout, kind: supKindRelease})
	if w := fail(bad); w.badAnswers != 1 {
		t.Errorf("after a timeout: %d in a row, want 1", w.badAnswers)
	}
}
