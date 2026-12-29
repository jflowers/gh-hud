// Fixtures captured from the pinned opencode v2 binary (2.6.7 — see
// testdata/pin.json, the provenance record design D5 calls for) against a
// scripted mock provider in an isolated HOME/XDG environment. Every file
// under testdata/opencode-v2-*.json is raw binary output; none is edited by
// hand. TestV2FixturesParse loads each one and pins the structural contract
// the version-dispatched decoders (task 1.2) will read: content instead of
// parts, a tool part's name and nested error object instead of v1's tool
// key and flat error, state.metadata.sessionID (capital D, where v1 wrote
// sessionId), background-subagent completion notices arriving as synthetic
// messages, a terminal idle message, info.parentID linking a child to its
// parent, and a session list that reports top-level sessions only.
//
// The question fixtures record what the pinned binary really does in a
// non-interactive run: it cancels the question with a tool.execution error.
// The autoQuestion metadata the spec's FR-006 describes is written by the
// auto-question plugin, which supports opencode 1.x only — no v2 plugin
// writes it today — so no v2 fixture carries it. The cancelled question part
// is the real v2 needs-a-human signal; the metadata contract stays for a
// future plugin that writes it into part state.

package dispatch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// v2QuestionCancelled is the pinned binary's exact cancellation error for a
// question asked during a non-interactive run.
const v2QuestionCancelled = "This non-interactive run cannot ask the user questions, so the question was cancelled. Continue without an answer; make reasonable assumptions and state them."

// v2Error is the nested error object v2 puts on a message and inside a tool
// part's state — v1 carried a flat error with different fields.
type v2Error struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

// v2ContentPart is the slice of a v2 content part these tests pin. A text
// part carries text; a tool part carries name, state.status, state.input and
// state.metadata — v1 called this array parts and the tool field tool.
type v2ContentPart struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Name  string `json:"name"`
	State *struct {
		Status string `json:"status"`
		Input  struct {
			Agent     string `json:"agent"`
			SessionID string `json:"sessionID"`
		} `json:"input"`
		Metadata *struct {
			SessionID string `json:"sessionID"`
		} `json:"metadata"`
		Error *v2Error `json:"error"`
	} `json:"state"`
}

type v2Message struct {
	Type    string          `json:"type"`
	Finish  string          `json:"finish"`
	Error   *v2Error        `json:"error"`
	Content []v2ContentPart `json:"content"`
}

// v2Export is the slice of a v2 session export the invariants need — the
// production decoders arrive with task 1.2 and keep the v1 tags untouched.
type v2Export struct {
	Info struct {
		ID        string `json:"id"`
		ParentID  string `json:"parentID"`
		Agent     string `json:"agent"`
		ProjectID string `json:"projectID"`
		Model     struct {
			ID         string `json:"id"`
			ProviderID string `json:"providerID"`
		} `json:"model"`
		Outcome  string `json:"outcome"`
		Title    string `json:"title"`
		Location struct {
			Directory string `json:"directory"`
		} `json:"location"`
	} `json:"info"`
	Messages []v2Message `json:"messages"`
}

// v2SessionEntry is one entry of `opencode session list --format json` under
// v2. Title is absent from the JSON when unset, so a v1-shaped decoder must
// not require it.
type v2SessionEntry struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Updated   int64  `json:"updated"`
	Created   int64  `json:"created"`
	ProjectID string `json:"projectId"`
	Directory string `json:"directory"`
}

func loadV2Export(t *testing.T, name string) *v2Export {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	var e v2Export
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatalf("parse fixture %s: %v", name, err)
	}
	return &e
}

// checkV2ExportShape asserts the invariants every captured export shares,
// whatever its scenario: a session id the production regexp accepts, the
// pinned capture's provider, a populated project and directory, a
// user-first message list that ends idle, and only the message and content
// part types v2 emits.
func checkV2ExportShape(t *testing.T, e *v2Export, name string) {
	t.Helper()
	if !sessionID.MatchString(e.Info.ID) {
		t.Errorf("%s: info.id %q is not a session id", name, e.Info.ID)
	}
	if e.Info.ProjectID == "" {
		t.Errorf("%s: info.projectID is empty", name)
	}
	if e.Info.Model.ProviderID != "mock" || e.Info.Model.ID != "mock-model" {
		t.Errorf("%s: info.model = %s/%s, want the pinned capture's mock/mock-model", name, e.Info.Model.ProviderID, e.Info.Model.ID)
	}
	if e.Info.Location.Directory == "" {
		t.Errorf("%s: info.location.directory is empty", name)
	}
	if len(e.Messages) == 0 {
		t.Fatalf("%s: no messages", name)
	}
	if e.Messages[0].Type != "user" {
		t.Errorf("%s: first message type = %q, want user", name, e.Messages[0].Type)
	}
	if last := e.Messages[len(e.Messages)-1]; last.Type != "idle" {
		t.Errorf("%s: last message type = %q, want the terminal idle message", name, last.Type)
	}
	for i, m := range e.Messages {
		switch m.Type {
		case "user", "assistant", "idle", "synthetic":
		default:
			t.Errorf("%s: message %d has type %q, not one v2 emits", name, i, m.Type)
		}
		for j, p := range m.Content {
			switch p.Type {
			case "text", "tool":
			default:
				t.Errorf("%s: message %d part %d has type %q, not text or tool", name, i, j, p.Type)
			}
			if p.Type == "tool" && (p.State == nil || p.State.Status == "") {
				t.Errorf("%s: message %d part %d is a tool part without state.status", name, i, j)
			}
		}
	}
}

// v2MessageTypes is the export's message-type sequence, in order.
func v2MessageTypes(e *v2Export) []string {
	out := make([]string, len(e.Messages))
	for i, m := range e.Messages {
		out[i] = m.Type
	}
	return out
}

// v2ToolParts returns every tool part with the given tool name, in order.
func v2ToolParts(e *v2Export, name string) []*v2ContentPart {
	var out []*v2ContentPart
	for i := range e.Messages {
		for j := range e.Messages[i].Content {
			if p := &e.Messages[i].Content[j]; p.Type == "tool" && p.Name == name {
				out = append(out, p)
			}
		}
	}
	return out
}

// v2AssistantTexts is every text part of every assistant message, in order,
// so the last entry is the run's final message — what a summary reads.
func v2AssistantTexts(e *v2Export) []string {
	var out []string
	for _, m := range e.Messages {
		if m.Type != "assistant" {
			continue
		}
		for _, p := range m.Content {
			if p.Type == "text" {
				out = append(out, p.Text)
			}
		}
	}
	return out
}

// TestV2FixturesParse loads every committed opencode v2 fixture without
// error, then pins each scenario's exact shape.
func TestV2FixturesParse(t *testing.T) {
	files, err := filepath.Glob("testdata/opencode-v2-*.json")
	if err != nil {
		t.Fatalf("glob fixtures: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no opencode-v2-*.json fixtures found")
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read fixture %s: %v", f, err)
		}
		if !json.Valid(b) {
			t.Errorf("%s is not valid JSON", f)
		}
	}

	ok := loadV2Export(t, "opencode-v2-export-ok.json")
	failed := loadV2Export(t, "opencode-v2-export-error.json")
	subagent := loadV2Export(t, "opencode-v2-export-subagent.json")
	child := loadV2Export(t, "opencode-v2-export-child.json")
	invalidID := loadV2Export(t, "opencode-v2-export-invalid-id.json")
	question := loadV2Export(t, "opencode-v2-export-question.json")

	t.Run("ok", func(t *testing.T) {
		checkV2ExportShape(t, ok, "opencode-v2-export-ok.json")
		if ok.Info.Outcome != "succeeded" || ok.Info.ParentID != "" {
			t.Errorf("ok: outcome=%q parentID=%q, want a plain succeeded run", ok.Info.Outcome, ok.Info.ParentID)
		}
		if ok.Info.Title != "opencode v2 fixture ok" {
			t.Errorf("ok: title = %q", ok.Info.Title)
		}
		if got := v2MessageTypes(ok); !slices.Equal(got, []string{"user", "assistant", "idle"}) {
			t.Errorf("ok: message types = %v", got)
		}
		if texts := v2AssistantTexts(ok); len(texts) != 1 || texts[0] != "The mock task finished: all three checks passed and nothing was left undone." {
			t.Errorf("ok: assistant texts = %q", texts)
		}
		if n := len(v2ToolParts(ok, "subagent")) + len(v2ToolParts(ok, "question")); n != 0 {
			t.Errorf("ok: %d tool parts, want none", n)
		}
		if ok.Messages[1].Finish != "stop" {
			t.Errorf("ok: assistant finish = %q, want stop", ok.Messages[1].Finish)
		}
	})

	t.Run("error", func(t *testing.T) {
		checkV2ExportShape(t, failed, "opencode-v2-export-error.json")
		if failed.Info.Outcome != "failed" {
			t.Errorf("error: outcome = %q, want failed", failed.Info.Outcome)
		}
		if got := v2MessageTypes(failed); !slices.Equal(got, []string{"user", "assistant", "idle"}) {
			t.Errorf("error: message types = %v", got)
		}
		m := failed.Messages[1]
		if m.Finish != "error" {
			t.Errorf("error: assistant finish = %q, want error", m.Finish)
		}
		if len(m.Content) != 0 {
			t.Errorf("error: errored assistant has %d content parts, want none", len(m.Content))
		}
		if m.Error == nil || m.Error.Type != "provider.internal" || m.Error.Message != "mock provider exploded" {
			t.Errorf("error: assistant error = %+v, want provider.internal %q", m.Error, "mock provider exploded")
		}
	})

	t.Run("subagent", func(t *testing.T) {
		checkV2ExportShape(t, subagent, "opencode-v2-export-subagent.json")
		if subagent.Info.Outcome != "succeeded" {
			t.Errorf("subagent: outcome = %q, want succeeded", subagent.Info.Outcome)
		}
		if got := v2MessageTypes(subagent); !slices.Equal(got, []string{"user", "assistant", "assistant", "idle", "synthetic", "assistant", "idle"}) {
			t.Errorf("subagent: message types = %v", got)
		}
		parts := v2ToolParts(subagent, "subagent")
		if len(parts) != 1 {
			t.Fatalf("subagent: %d subagent parts, want one", len(parts))
		}
		p := parts[0]
		if p.State.Status != "completed" {
			t.Errorf("subagent: part status = %q, want completed", p.State.Status)
		}
		if p.State.Input.Agent != "helper" {
			t.Errorf("subagent: part input agent = %q, want helper", p.State.Input.Agent)
		}
		if p.State.Metadata == nil || !sessionID.MatchString(p.State.Metadata.SessionID) {
			t.Fatalf("subagent: part metadata.sessionID = %+v, want the child session id", p.State.Metadata)
		}
		if p.State.Metadata.SessionID != child.Info.ID {
			t.Errorf("subagent: metadata.sessionID = %q, want the child fixture's id %q", p.State.Metadata.SessionID, child.Info.ID)
		}
		if p.State.Error != nil {
			t.Errorf("subagent: part error = %+v, want none", p.State.Error)
		}
		texts := v2AssistantTexts(subagent)
		if len(texts) != 2 || texts[1] != "The background subagent reported completion and the parent run is complete." {
			t.Errorf("subagent: assistant texts = %q", texts)
		}
	})

	t.Run("child", func(t *testing.T) {
		checkV2ExportShape(t, child, "opencode-v2-export-child.json")
		if child.Info.ParentID != subagent.Info.ID {
			t.Errorf("child: parentID = %q, want the subagent fixture's id %q", child.Info.ParentID, subagent.Info.ID)
		}
		if child.Info.Agent != "helper" {
			t.Errorf("child: agent = %q, want helper", child.Info.Agent)
		}
		if child.Info.Outcome != "succeeded" {
			t.Errorf("child: outcome = %q, want succeeded", child.Info.Outcome)
		}
		if got := v2MessageTypes(child); !slices.Equal(got, []string{"user", "assistant", "assistant", "idle"}) {
			t.Errorf("child: message types = %v", got)
		}
		parts := v2ToolParts(child, "question")
		if len(parts) != 1 {
			t.Fatalf("child: %d question parts, want one", len(parts))
		}
		p := parts[0]
		if p.State.Status != "error" {
			t.Errorf("child: question status = %q, want error", p.State.Status)
		}
		if p.State.Error == nil || p.State.Error.Type != "tool.execution" || p.State.Error.Message != v2QuestionCancelled {
			t.Errorf("child: question error = %+v, want tool.execution cancellation", p.State.Error)
		}
		if texts := v2AssistantTexts(child); len(texts) != 1 || texts[0] == "" {
			t.Errorf("child: assistant texts = %q, want one non-empty final message", texts)
		}
	})

	t.Run("invalid id", func(t *testing.T) {
		checkV2ExportShape(t, invalidID, "opencode-v2-export-invalid-id.json")
		if invalidID.Info.Outcome != "succeeded" {
			t.Errorf("invalid id: outcome = %q, want succeeded", invalidID.Info.Outcome)
		}
		parts := v2ToolParts(invalidID, "subagent")
		if len(parts) != 2 {
			t.Fatalf("invalid id: %d subagent parts, want two", len(parts))
		}
		bad, good := parts[0], parts[1]
		if bad.State.Status != "error" {
			t.Errorf("invalid id: first part status = %q, want error", bad.State.Status)
		}
		if bad.State.Input.SessionID != "ses_bad-id!" {
			t.Errorf("invalid id: first part input.sessionID = %q, want ses_bad-id!", bad.State.Input.SessionID)
		}
		if bad.State.Error == nil || bad.State.Error.Message != "Subagent session not found: ses_bad-id!" {
			t.Errorf("invalid id: first part error = %+v, want the not-found error", bad.State.Error)
		}
		if good.State.Status != "completed" {
			t.Errorf("invalid id: second part status = %q, want completed", good.State.Status)
		}
		if good.State.Input.SessionID != "" {
			t.Errorf("invalid id: second part input.sessionID = %q, want unset", good.State.Input.SessionID)
		}
		if good.State.Metadata == nil || !sessionID.MatchString(good.State.Metadata.SessionID) {
			t.Fatalf("invalid id: second part metadata.sessionID = %+v, want a real child id", good.State.Metadata)
		}
		if good.State.Metadata.SessionID == child.Info.ID {
			t.Errorf("invalid id: second part points at the subagent fixture's child; each capture has its own child")
		}
	})

	t.Run("question", func(t *testing.T) {
		checkV2ExportShape(t, question, "opencode-v2-export-question.json")
		if question.Info.Outcome != "succeeded" {
			t.Errorf("question: outcome = %q, want succeeded", question.Info.Outcome)
		}
		if got := v2MessageTypes(question); !slices.Equal(got, []string{"user", "assistant", "assistant", "idle"}) {
			t.Errorf("question: message types = %v", got)
		}
		parts := v2ToolParts(question, "question")
		if len(parts) != 1 {
			t.Fatalf("question: %d question parts, want one", len(parts))
		}
		p := parts[0]
		if p.State.Status != "error" {
			t.Errorf("question: status = %q, want error", p.State.Status)
		}
		if p.State.Error == nil || p.State.Error.Type != "tool.execution" || p.State.Error.Message != v2QuestionCancelled {
			t.Errorf("question: error = %+v, want tool.execution cancellation", p.State.Error)
		}
		if texts := v2AssistantTexts(question); len(texts) != 1 || texts[0] != "The question could not be answered, so the run stops here for a person to decide." {
			t.Errorf("question: assistant texts = %q", texts)
		}
	})

	t.Run("session list", func(t *testing.T) {
		b, err := os.ReadFile("testdata/opencode-v2-sessions.json")
		if err != nil {
			t.Fatalf("read session list fixture: %v", err)
		}
		var entries []v2SessionEntry
		if err := json.Unmarshal(b, &entries); err != nil {
			t.Fatalf("parse session list fixture: %v", err)
		}
		want := []string{ok.Info.ID, failed.Info.ID, subagent.Info.ID, invalidID.Info.ID, question.Info.ID}
		got := make([]string, len(entries))
		for i, e := range entries {
			if !sessionID.MatchString(e.ID) {
				t.Errorf("session list: entry %d id %q is not a session id", i, e.ID)
			}
			if e.ProjectID == "" || e.Directory == "" {
				t.Errorf("session list: entry %d has empty project or directory", i)
			}
			if e.Created > e.Updated {
				t.Errorf("session list: entry %d created %d after updated %d", i, e.Created, e.Updated)
			}
			got[i] = e.ID
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("session list: ids = %v, want exactly the five parent exports %v", got, want)
		}
		if slices.Contains(got, child.Info.ID) {
			t.Errorf("session list: contains the child %s; v2 lists top-level sessions only", child.Info.ID)
		}
	})
}

// TestV2FixtureIntegrity fails when any committed v2 fixture's SHA256
// drifts from testdata/pin.json, or when a fixture is committed without a
// pin entry — a replaced binary or a hand-edited fixture is detected, not
// just discouraged (design D5). Fixtures are re-captured from the pinned
// binary, never patched by hand.
func TestV2FixtureIntegrity(t *testing.T) {
	var pin struct {
		Version  string            `json:"version"`
		Source   string            `json:"source"`
		Checksum string            `json:"checksum"`
		Fixtures map[string]string `json:"fixtures"`
	}
	b, err := os.ReadFile("testdata/pin.json")
	if err != nil {
		t.Fatalf("read pin.json: %v", err)
	}
	if err := json.Unmarshal(b, &pin); err != nil {
		t.Fatalf("parse pin.json: %v", err)
	}
	if pin.Version != "2.6.7" {
		t.Errorf("pin.json version = %q, want 2.6.7", pin.Version)
	}
	if pin.Source == "" {
		t.Error("pin.json source is empty")
	}
	sum, err := hex.DecodeString(pin.Checksum)
	if err != nil || len(sum) != sha256.Size {
		t.Fatalf("pin.json checksum %q is not a SHA256 hex digest", pin.Checksum)
	}
	for _, name := range slices.Sorted(maps.Keys(pin.Fixtures)) {
		path := filepath.Join("testdata", name)
		got, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("pinned fixture %s: %v", name, err)
			continue
		}
		h := sha256.Sum256(got)
		if digest := hex.EncodeToString(h[:]); digest != pin.Fixtures[name] {
			t.Errorf("fixture %s drifted: pin has %s, file hashes %s — re-capture from the pinned binary, never hand-edit", name, pin.Fixtures[name], digest)
		}
	}
	files, err := filepath.Glob("testdata/opencode-v2-*.json")
	if err != nil {
		t.Fatalf("glob fixtures: %v", err)
	}
	for _, f := range files {
		if _, ok := pin.Fixtures[filepath.Base(f)]; !ok {
			t.Errorf("fixture %s has no pin.json entry", filepath.Base(f))
		}
	}
}
