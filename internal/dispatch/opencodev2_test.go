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
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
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

// pinVersionRE accepts exactly a dotted numeric triple — the only version
// shape dispatch-opencode-ci FR-001 lets reach a CI path or command.
// pinSHA256RE accepts exactly a lowercase SHA256 hex digest — the shape
// every SHA256 field in a pin file must have.
var (
	pinVersionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)
	pinSHA256RE  = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

// TestPinFixtureIntegrity fails closed when either committed pin file —
// testdata/pin.json for v2, testdata/pin-v1.json for v1 — breaks the
// contract the dispatch CI matrix downloads against
// (dispatch-opencode-ci FR-001; design D1 of
// openspec/changes/test-dispatch-against-a-pinned-opencode): the version
// is a dotted numeric triple, the url is an HTTPS tarball from the pin's
// one allowlisted official origin (github.com/anomalyco/opencode for v2,
// registry.npmjs.org for v1 — no userinfo, default port, no query or
// fragment, exact host match), the checksum is the SHA256 of the tarball
// the url names — checked against the OPENCODE_TARBALL download when the
// environment names one, scoped by OPENCODE_PIN to the leg's own pin so
// each leg validates only the tarball it downloaded — and every fixture
// SHA matches its committed file. A replaced binary or a hand-edited
// fixture is detected, not just discouraged; fixtures are re-captured
// from the pinned binary, never patched by hand (the capture discipline
// of read-sessions-from-both-opencode-v1-and design D5).
func TestPinFixtureIntegrity(t *testing.T) {
	pins := []struct {
		name   string
		path   string
		origin string // the one allowlisted official origin this pin's url must use exactly
		glob   string // committed fixtures that must have a pin entry; "" when none exist yet
	}{
		{name: "v2", path: "testdata/pin.json", origin: "github.com/anomalyco/opencode", glob: "testdata/opencode-v2-*.json"},
		{name: "v1", path: "testdata/pin-v1.json", origin: "registry.npmjs.org"},
	}
	// Order matches the pins table, so tarballPinError's message reads
	// "want one of v2, v1"; TestTarballPinError carries the same names.
	names := []string{"v2", "v1"}
	tarball, tarballPin := tarballScope(t, names)
	for _, pin := range pins {
		t.Run(pin.name, func(t *testing.T) {
			var p struct {
				Version  string            `json:"version"`
				Source   string            `json:"source"`
				URL      string            `json:"url"`
				Checksum string            `json:"checksum"`
				Fixtures map[string]string `json:"fixtures"`
			}
			b, err := os.ReadFile(pin.path)
			if err != nil {
				t.Fatalf("read %s: %v", pin.path, err)
			}
			if err := json.Unmarshal(b, &p); err != nil {
				t.Fatalf("parse %s: %v", pin.path, err)
			}
			if !pinVersionRE.MatchString(p.Version) {
				t.Errorf("%s version %q is not a dotted numeric triple", pin.path, p.Version)
			}
			if err := pinURLError(p.URL, pin.origin); err != nil {
				t.Errorf("%s url: %v", pin.path, err)
			}
			if !pinSHA256RE.MatchString(p.Checksum) {
				t.Errorf("%s checksum %q is not a lowercase SHA256 hex digest", pin.path, p.Checksum)
			}
			if p.Source == "" {
				t.Errorf("%s source is empty", pin.path)
			}
			checkPinFixtures(t, pin.path, p.Fixtures, pin.glob)
			if tarball != "" && tarballPin == pin.name {
				t.Run("tarball", func(t *testing.T) {
					data, err := os.ReadFile(tarball)
					if err != nil {
						t.Fatalf("read OPENCODE_TARBALL %s: %v", tarball, err)
					}
					sum := sha256.Sum256(data)
					if digest := hex.EncodeToString(sum[:]); digest != p.Checksum {
						t.Errorf("tarball %s hashes %s, %s checksum says %s", tarball, digest, pin.path, p.Checksum)
					}
				})
			}
		})
	}
}

// TestTarballPinError covers the OPENCODE_PIN scoping contract of
// TestPinFixtureIntegrity: a CI leg's OPENCODE_TARBALL download is
// checked only against the pin OPENCODE_PIN names, a name matching no
// pin fails closed (a typo must not silently skip the tarball check),
// and a local run with no OPENCODE_TARBALL needs no pin name.
func TestTarballPinError(t *testing.T) {
	names := []string{"v1", "v2"}
	for _, test := range []struct {
		name       string
		tarball    string
		tarballPin string
		wantErr    bool
	}{
		{name: "no tarball needs no pin name", tarball: "", tarballPin: ""},
		{name: "the leg's own pin matches", tarball: "opencode.tgz", tarballPin: "v1"},
		{name: "the other pin matches too", tarball: "opencode.tgz", tarballPin: "v2"},
		{name: "a tarball without a pin name", tarball: "opencode.tgz", tarballPin: "", wantErr: true},
		{name: "a pin name no pin table carries", tarball: "opencode.tgz", tarballPin: "v3", wantErr: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := tarballPinError(test.tarball, test.tarballPin, names)
			if !test.wantErr {
				if err != nil {
					t.Errorf("tarballPinError(%q, %q, %v) = %v, want nil", test.tarball, test.tarballPin, names, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("tarballPinError(%q, %q, %v) = nil, want an error", test.tarball, test.tarballPin, names)
			}
			if !strings.Contains(err.Error(), "OPENCODE_PIN") || !strings.Contains(err.Error(), strings.Join(names, ", ")) {
				t.Errorf("error %q does not name OPENCODE_PIN and the valid pins %s", err, strings.Join(names, ", "))
			}
		})
	}
}

// tarballScope reads the CI-exported OPENCODE_TARBALL/OPENCODE_PIN
// pair and fails the test when the pair is inconsistent. A CI matrix
// leg downloads only its own pin's tarball and exports it as
// OPENCODE_TARBALL, so the tarball subtest must run only for the pin
// OPENCODE_PIN names: one tarball can never hash to two different
// checksums, so a cross-pin check would fail every leg in CI. Local
// runs set neither env var and skip the download check; the committed
// fixture files still verify against their SHAs.
func tarballScope(t *testing.T, names []string) (tarball, pin string) {
	t.Helper()
	tarball, pin = os.Getenv("OPENCODE_TARBALL"), os.Getenv("OPENCODE_PIN")
	if err := tarballPinError(tarball, pin, names); err != nil {
		t.Fatal(err)
	}
	return tarball, pin
}

// pinURLError validates a pin file's url against its one allowlisted
// official release origin ("host" or "host/repo"): HTTPS scheme, no
// userinfo, empty or default port, no query or fragment, and an exact
// host match — no suffix or subdomain slop. An origin carrying a repo
// path additionally binds the url's path to that repo, so a sibling
// repo under the same host does not pass either. nil means the url is
// exactly that origin's shape; FR-001 fails CI closed on anything else
// before download.
func pinURLError(raw, origin string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("parse %q: %w", raw, err)
	}
	if u.Scheme != "https" {
		return fmt.Errorf("scheme %q is not https", u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("userinfo %q is not allowed", u.User.String())
	}
	if port := u.Port(); port != "" && port != "443" {
		return fmt.Errorf("port %q is not empty or the https default", port)
	}
	if u.ForceQuery || u.RawQuery != "" {
		return fmt.Errorf("query %q is not allowed", u.RawQuery)
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return fmt.Errorf("fragment %q is not allowed", u.Fragment)
	}
	host, repo, _ := strings.Cut(origin, "/")
	if u.Hostname() != host {
		return fmt.Errorf("host %q is not the allowlisted origin host %q (exact match, no suffix or subdomain)", u.Hostname(), host)
	}
	if repo != "" && u.Path != "/"+repo && !strings.HasPrefix(u.Path, "/"+repo+"/") {
		return fmt.Errorf("path %q is not under the allowlisted origin %q", u.Path, origin)
	}
	return nil
}

// tarballPinError validates the OPENCODE_TARBALL scoping inputs: when the
// environment names a tarball download, OPENCODE_PIN must name one of the
// pin table's pins, so the download is checked against its own pin only.
// A name that matches no pin is an error — a typo would otherwise
// silently skip the check for every pin. An empty OPENCODE_TARBALL (local
// runs) needs no scoping: the download check simply does not run.
func tarballPinError(tarball, tarballPin string, pinNames []string) error {
	if tarball == "" {
		return nil
	}
	if !slices.Contains(pinNames, tarballPin) {
		return fmt.Errorf("OPENCODE_TARBALL %s set but OPENCODE_PIN %q names no pin (want one of %s)", tarball, tarballPin, strings.Join(pinNames, ", "))
	}
	return nil
}

// checkPinFixtures fails closed when a pin's fixture map breaks: a SHA
// that is not a lowercase hex digest, an entry whose committed testdata
// file hashes differently (drift — re-capture from the pinned binary,
// never hand-edit), or — when glob is set — a committed fixture the pin
// does not cover at all.
func checkPinFixtures(t *testing.T, pinPath string, fixtures map[string]string, glob string) {
	t.Helper()
	for _, name := range slices.Sorted(maps.Keys(fixtures)) {
		want := fixtures[name]
		if !pinSHA256RE.MatchString(want) {
			t.Errorf("%s fixture %s SHA %q is not a lowercase SHA256 hex digest", pinPath, name, want)
			continue
		}
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Errorf("pinned fixture %s: %v", name, err)
			continue
		}
		sum := sha256.Sum256(b)
		if digest := hex.EncodeToString(sum[:]); digest != want {
			t.Errorf("fixture %s drifted: pin has %s, file hashes %s — re-capture from the pinned binary, never hand-edit", name, want, digest)
		}
	}
	if glob == "" {
		return
	}
	files, err := filepath.Glob(glob)
	if err != nil {
		t.Fatalf("glob fixtures: %v", err)
	}
	for _, f := range files {
		if _, ok := fixtures[filepath.Base(f)]; !ok {
			t.Errorf("fixture %s has no %s entry", filepath.Base(f), pinPath)
		}
	}
}

// v2ExportText returns the raw bytes of a committed v2 fixture — what
// `opencode export` prints on a v2 host, and what judgeSession parses.
func v2ExportText(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return string(b)
}

// decodeExport unmarshals an export through the production decoder, for
// tests that call the exportedSession methods directly.
func decodeExport(t *testing.T, out string) exportedSession {
	t.Helper()
	var s exportedSession
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	return s
}

// FR-009: an export that parses as JSON but matches neither decoder is
// unknown — code nil, never ok — and sessionFailed reports it instead of
// dereferencing a missing code.
func TestUnknownShapeIsUnknown(t *testing.T) {
	const want = "unknown export shape: the messages match neither the v1 nor the v2 export layout"
	for _, c := range []struct{ name, out string }{
		{"role outside info", `{"messages":[{"info":{},"role":"assistant"}]}`},
		{"empty type", `{"messages":[{"type":""}]}`},
		{"empty message object", `{"messages":[{}]}`},
		{"mixed majors", `{"messages":[{"info":{"role":"user"}},{"type":"assistant"}]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, err := judgeSession(c.out)
			if err != nil {
				t.Fatalf("judgeSession: %v", err)
			}
			if o.code != nil {
				t.Errorf("code = %d, want nil (unknown)", *o.code)
			}
			if o.reason != want {
				t.Errorf("reason = %q, want %q", o.reason, want)
			}
			if o.unreachable {
				t.Error("unreachable = true, want false")
			}
		})
	}
	if _, err := sessionFailed(`{"messages":[{}]}`); err == nil || err.Error() != want {
		t.Errorf("sessionFailed = %v, want error %q", err, want)
	}
}

// judgeSession reads a v2 export through the same branches as a v1 one:
// the decoder folds v2 into the canonical v1 view (design D3), so every
// captured scenario lands where its v1 twin does — and the session-level
// error on v2's terminal idle message still fails the run (FR-005),
// whether a turn came before it or the idle error is the whole session.
func TestJudgeSession_V2Exports(t *testing.T) {
	const cancelled = "a person must decide: the non-interactive run cancelled its question"
	for _, c := range []struct {
		name        string
		out         string
		code        int
		reason      string
		human       bool
		humanReason string
		children    []string
		drops       []string
	}{
		{"ok", v2ExportText(t, "opencode-v2-export-ok.json"), 0, "", false, "", nil, nil},
		{"provider error", v2ExportText(t, "opencode-v2-export-error.json"), 1, "provider.internal: mock provider exploded", false, "", nil, nil},
		{"subagent", v2ExportText(t, "opencode-v2-export-subagent.json"), 0, "", false, "", []string{"ses_d3c1f73d4ffe2Ro1CMxYoMMxxd"}, nil},
		{"cancelled question", v2ExportText(t, "opencode-v2-export-question.json"), 1, cancelled, true, cancelled, nil, nil},
		{"child", v2ExportText(t, "opencode-v2-export-child.json"), 1, cancelled, true, cancelled, nil, nil},
		{"invalid child id", v2ExportText(t, "opencode-v2-export-invalid-id.json"), 0, "", false, "", []string{"ses_d3c1f61b3ffe7H32KIHCLBr437"}, []string{`bad subagent session id "ses_bad-id!"`}},
		{"idle error", `{"messages":[{"type":"user"},{"type":"assistant","finish":"stop","content":[{"type":"text","text":"done"}]},{"type":"idle","error":{"type":"api.timeout","message":"the run timed out"}}]}`, 1, "api.timeout: the run timed out", false, "", nil, nil},
		{"idle error only", `{"messages":[{"type":"idle","error":{"type":"api.timeout","message":"the run timed out"}}]}`, 1, "api.timeout: the run timed out", false, "", nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, err := judgeSession(c.out)
			if err != nil {
				t.Fatalf("judgeSession: %v", err)
			}
			if o.code == nil || *o.code != c.code {
				t.Errorf("code = %v, want %d", o.code, c.code)
			}
			if o.reason != c.reason {
				t.Errorf("reason = %q, want %q", o.reason, c.reason)
			}
			if o.humanNeeded != c.human || o.humanReason != c.humanReason {
				t.Errorf("human = %v (%q), want %v (%q)", o.humanNeeded, o.humanReason, c.human, c.humanReason)
			}
			if !slices.Equal(o.children, c.children) {
				t.Errorf("children = %v, want %v", o.children, c.children)
			}
			if !slices.Equal(o.droppedChildren, c.drops) {
				t.Errorf("droppedChildren = %v, want %v", o.droppedChildren, c.drops)
			}
		})
	}
}

// childSessions collects foreground subagent ids from both majors' tool
// spellings, in order and deduplicated, and refuses an id outside the
// ses_ shape at extraction — reporting it, never handing it to an export
// (FR-007).
func TestChildSessions(t *testing.T) {
	v1Task := func(id string, background bool) string {
		return fmt.Sprintf(`{"type":"tool","tool":"task","state":{"metadata":{"sessionId":%q,"background":%v}}}`, id, background)
	}
	for _, c := range []struct {
		name  string
		out   string
		ids   []string
		drops []string
	}{
		{"v1 order, dedup, background skipped", `{"messages":[{"info":{"role":"assistant"},"parts":[` +
			v1Task("ses_a", false) + "," + v1Task("ses_b", true) + "," + v1Task("ses_a", false) + "," + v1Task("ses_b", false) + `]}]}`,
			[]string{"ses_a", "ses_b"}, nil},
		{"v1 invalid id refused", `{"messages":[{"info":{"role":"assistant"},"parts":[` + v1Task("bad", false) + `]}]}`,
			nil, []string{`bad subagent session id "bad"`}},
		{"v2 capital-D metadata", v2ExportText(t, "opencode-v2-export-subagent.json"),
			[]string{"ses_d3c1f73d4ffe2Ro1CMxYoMMxxd"}, nil},
		{"v2 follow-up id from state.input", `{"messages":[{"type":"assistant","content":[{"type":"tool","name":"subagent","state":{"status":"error","input":{"sessionID":"ses_followup"}}}]}]}`,
			[]string{"ses_followup"}, nil},
		{"v2 invalid id refused", v2ExportText(t, "opencode-v2-export-invalid-id.json"),
			[]string{"ses_d3c1f61b3ffe7H32KIHCLBr437"}, []string{`bad subagent session id "ses_bad-id!"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			ids, drops := decodeExport(t, c.out).childSessions()
			if !slices.Equal(ids, c.ids) {
				t.Errorf("ids = %v, want %v", ids, c.ids)
			}
			if !slices.Equal(drops, c.drops) {
				t.Errorf("drops = %v, want %v", drops, c.drops)
			}
		})
	}
}

// lastQuestion reads the needs-a-human signal from either major
// (FR-006): the auto-question plugin's metadata — v1 today, v2 when a
// plugin writes it into part state — or the tool.execution cancellation
// a headless v2 run records in the question part's state.
func TestLastQuestion(t *testing.T) {
	meta := `{"v":1,"outcome":"gated","answered":0,"total":1,"humanGate":true,"humanNeeded":true}`
	v1Part := `{"type":"tool","tool":"question","state":{"status":"completed","metadata":{"autoQuestion":` + meta + `}}}`
	v2Part := func(state string) string {
		return `{"type":"tool","name":"question","state":` + state + `}`
	}
	gated := &autoQuestionMeta{V: 1, Outcome: "gated", Total: 1, HumanGate: true, HumanNeeded: true}
	for _, c := range []struct {
		name string
		out  string
		want *autoQuestionMeta
	}{
		{"v1 plugin metadata", `{"messages":[{"info":{"role":"assistant"},"parts":[` + v1Part + `]}]}`, gated},
		{"v2 plugin metadata in part state", `{"messages":[{"type":"assistant","content":[` +
			v2Part(`{"status":"completed","metadata":{"autoQuestion":`+meta+`}}`) + `]}]}`, gated},
		{"v2 cancelled", v2ExportText(t, "opencode-v2-export-question.json"), &autoQuestionMeta{V: 1, HumanNeeded: true, Cancelled: true}},
		{"v2 cancelled in a subagent's session", v2ExportText(t, "opencode-v2-export-child.json"), &autoQuestionMeta{V: 1, HumanNeeded: true, Cancelled: true}},
		{"v2 other tool error", `{"messages":[{"type":"assistant","content":[` +
			v2Part(`{"status":"error","error":{"type":"tool.schema","message":"bad input"}}`) + `]}]}`, nil},
		{"v2 clean question", `{"messages":[{"type":"assistant","content":[` +
			v2Part(`{"status":"completed"}`) + `]}]}`, nil},
		{"no question", v2ExportText(t, "opencode-v2-export-ok.json"), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			q := decodeExport(t, c.out).lastQuestion()
			if q == nil || c.want == nil {
				if q != nil || c.want != nil {
					t.Fatalf("lastQuestion = %+v, want %+v", q, c.want)
				}
				return
			}
			if *q != *c.want {
				t.Errorf("lastQuestion = %+v, want %+v", *q, *c.want)
			}
		})
	}
}

// FR-008: a question cancelled inside a v2 subagent fails the parent run
// that carried on without it — the walk reaches the child through the
// parent's subagent part, and the reason says where the question landed.
func TestSubagentQuestions(t *testing.T) {
	parent := v2ExportText(t, "opencode-v2-export-subagent.json")
	child := v2ExportText(t, "opencode-v2-export-child.json")
	d := newTestDispatcher(t, "refuse")
	d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
		switch id {
		case "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl":
			return parent, nil
		case "ses_d3c1f73d4ffe2Ro1CMxYoMMxxd":
			return child, nil
		}
		return "", fmt.Errorf("no session %s", id)
	}
	o := d.readOutcome(context.Background(), Machine{Local: true, Enabled: true}, "/w", "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl")
	const want = "a person must decide (in a subagent): the non-interactive run cancelled its question"
	if !o.humanNeeded || o.code == nil || *o.code != 1 {
		t.Fatalf("human %v code %v, want a failed run needing a person", o.humanNeeded, o.code)
	}
	if o.humanReason != want || o.reason != want {
		t.Errorf("reason %q / humanReason %q, want %q", o.reason, o.humanReason, want)
	}
}

// The summary is the last non-empty assistant text — in a v2 export that
// is the last real turn's text, after the terminal idle message is
// dropped and synthetic background notices are skipped.
func TestJudgeSessionSummary_V2Exports(t *testing.T) {
	for _, c := range []struct{ name, fixture, want string }{
		{"ok", "opencode-v2-export-ok.json", "The mock task finished: all three checks passed and nothing was left undone."},
		{"subagent", "opencode-v2-export-subagent.json", "The background subagent reported completion and the parent run is complete."},
		{"question", "opencode-v2-export-question.json", "The question could not be answered, so the run stops here for a person to decide."},
		{"child", "opencode-v2-export-child.json", "Child work complete: the question was cancelled, so the child finished on its own."},
		{"error", "opencode-v2-export-error.json", ""},
		{"invalid id", "opencode-v2-export-invalid-id.json", "The background subagent reported completion and the parent run is complete."},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, err := judgeSession(v2ExportText(t, c.fixture))
			if err != nil {
				t.Fatalf("judgeSession: %v", err)
			}
			if o.summary != c.want {
				t.Errorf("summary = %q, want %q", o.summary, c.want)
			}
		})
	}
}

// A v2 assistant names its model in a top-level object; judgeSession reads
// it through the same backward scan as v1's providerID/modelID (FR-005).
func TestModel_V2Exports(t *testing.T) {
	for _, c := range []struct {
		name, out, want string
	}{
		{"fixture model", v2ExportText(t, "opencode-v2-export-ok.json"), "mock/mock-model"},
		{"last assistant with a model", `{"messages":[{"type":"assistant","model":{"id":"old","providerID":"anthropic"},"content":[]},{"type":"user"},{"type":"assistant","finish":"stop","content":[{"type":"text","text":"done"}]},{"type":"idle"}]}`, "anthropic/old"},
		{"no model", `{"messages":[{"type":"assistant","finish":"stop","content":[{"type":"text","text":"done"}]},{"type":"idle"}]}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, err := judgeSession(c.out)
			if err != nil {
				t.Fatalf("judgeSession: %v", err)
			}
			if o.model != c.want {
				t.Errorf("model = %q, want %q", o.model, c.want)
			}
		})
	}
}

// sessionFailed reads a v2 export through the same branches: a clean stop
// passes, and a provider error or a cancelled question fails the run.
func TestSessionFailed_V2Exports(t *testing.T) {
	for _, c := range []struct {
		name    string
		fixture string
		want    bool
	}{
		{"ok", "opencode-v2-export-ok.json", false},
		{"provider error", "opencode-v2-export-error.json", true},
		{"cancelled question", "opencode-v2-export-question.json", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := sessionFailed(v2ExportText(t, c.fixture))
			if err != nil {
				t.Fatalf("sessionFailed: %v", err)
			}
			if got != c.want {
				t.Errorf("failed = %v, want %v", got, c.want)
			}
		})
	}
}
