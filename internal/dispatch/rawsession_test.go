package dispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRawSession_DecodesV1AndV2 pins the version-dispatched session-list
// decoders (task 1.2, design D1/D3): a payload for a known major decodes
// into the same canonical rawSession fields — the v2 fixture's entries
// field for field — and an unknown major or a shape neither decoder handles
// fails closed instead of yielding an empty or partial list (FR-002).
func TestRawSession_DecodesV1AndV2(t *testing.T) {
	v2Fixture, err := os.ReadFile(filepath.Join("testdata", "opencode-v2-sessions.json"))
	if err != nil {
		t.Fatalf("read v2 session fixture: %v", err)
	}
	// The v2 fixture's five entries in fixture order; testdata/pin.json
	// locks the fixture bytes, so these expected values cannot drift.
	wantV2 := []rawSession{
		{ID: "ses_d3c1f4dbcffeJ19e6CoxbjUMtN", Title: "opencode v2 fixture question", Updated: 1798582612637, Created: 1798582612550, Directory: "/tmp/opencode/env/work"},
		{ID: "ses_d3c1f622effehxkjPS9ygPfXa6", Title: "opencode v2 fixture invalid id", Updated: 1798582607600, Created: 1798582607315, Directory: "/tmp/opencode/env/work"},
		{ID: "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl", Title: "opencode v2 fixture subagent", Updated: 1798582603079, Created: 1798582602715, Directory: "/tmp/opencode/env/work"},
		{ID: "ses_d3c20cca8ffeRt9BGh2K2NOp2j", Title: "opencode v2 fixture error", Updated: 1798582597325, Created: 1798582514521, Directory: "/tmp/opencode/env/work"},
		{ID: "ses_d3c20de3fffeBkcDpiav7z4p1g", Title: "opencode v2 fixture ok", Updated: 1798582510095, Created: 1798582510019, Directory: "/tmp/opencode/env/work"},
	}
	for _, tc := range []struct {
		name    string
		major   int
		input   []byte
		want    []rawSession
		wantErr string
	}{
		{
			name:  "v1 payload through major 1",
			major: 1,
			input: []byte(`[{"id":"ses_1","title":"write tests","updated":1700000000123,"created":1700000000000,"directory":"/w/acme"},{"id":"ses_2"}]`),
			want: []rawSession{
				{ID: "ses_1", Title: "write tests", Updated: 1700000000123, Created: 1700000000000, Directory: "/w/acme"},
				{ID: "ses_2"}, // a sparse v1 entry decodes missing keys to zero values, as the tags always have
			},
		},
		{
			name:  "v2 fixture through major 2",
			major: 2,
			input: v2Fixture,
			want:  wantV2,
		},
		{
			name:  "v2 entry without title decodes to the zero value",
			major: 2,
			input: []byte(`[{"id":"ses_9","updated":1798582612637,"created":1798582612550,"projectId":"e039fda65eb47f1603a08b3ad4fe9a35f3abba9f","directory":"/tmp/opencode/env/work"}]`),
			want:  []rawSession{{ID: "ses_9", Updated: 1798582612637, Created: 1798582612550, Directory: "/tmp/opencode/env/work"}},
		},
		{
			name:  "empty list stays empty",
			major: 2,
			input: []byte(`[]`),
			want:  []rawSession{},
		},
		{
			name:    "unknown major fails closed",
			major:   3,
			input:   v2Fixture,
			wantErr: "opencode session list: unsupported opencode major 3",
		},
		{
			name:    "major zero, an unreadable version, fails closed",
			major:   0,
			input:   []byte(`[]`),
			wantErr: "opencode session list: unsupported opencode major 0",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeSessions(tc.major, tc.input)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("decodeSessions(%d) error = %v, want %q", tc.major, err, tc.wantErr)
				}
				if got != nil {
					t.Errorf("decodeSessions(%d) = %+v alongside its error, want nil", tc.major, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("decodeSessions(%d): %v", tc.major, err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("decoded %d sessions %+v, want %d %+v", len(got), got, len(tc.want), tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Errorf("entry %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}

	// A payload in a shape neither decoder handles — not a JSON array of
	// session objects — errors rather than decoding an empty or partial
	// list (FR-002 fails closed; task 2.2 turns the error into unknown).
	t.Run("unhandled shape fails closed", func(t *testing.T) {
		for _, major := range []int{1, 2} {
			for _, in := range []string{`{"sessions":[]}`, `[{"id":`} {
				got, err := decodeSessions(major, []byte(in))
				if err == nil || !strings.Contains(err.Error(), "opencode session list") {
					t.Errorf("decodeSessions(%d, %q) error = %v, want a wrapped opencode session list error", major, in, err)
				}
				if got != nil {
					t.Errorf("decodeSessions(%d, %q) = %+v alongside its error, want nil", major, in, got)
				}
			}
		}
	})
}
