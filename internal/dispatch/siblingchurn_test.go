package dispatch

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// buildSiblingDiff builds a .uf/sibling-repos.yaml diff whose context is
// head and whose added lines are added, with a computed hunk header. Both
// predicates read the header's old start (always 1 here); the counts are
// exact so the fixture stays a faithful git artifact.
func buildSiblingDiff(head string, added []string) string {
	headLines := strings.Split(strings.TrimSuffix(head, "\n"), "\n")
	var b strings.Builder
	b.WriteString("diff --git a/.uf/sibling-repos.yaml b/.uf/sibling-repos.yaml\n")
	b.WriteString("index 123..456 100644\n")
	b.WriteString("--- a/.uf/sibling-repos.yaml\n")
	b.WriteString("+++ b/.uf/sibling-repos.yaml\n")
	b.WriteString("@@ -1," + strconv.Itoa(len(headLines)) + " +1," + strconv.Itoa(len(headLines)+len(added)) + " @@\n")
	for _, l := range headLines {
		b.WriteString(" " + l + "\n")
	}
	for _, a := range added {
		b.WriteString("+" + a + "\n")
	}
	return b.String()
}

// buildSiblingDiffWindowed builds a git-realistic single-hunk diff whose
// context begins mid-file at oldStart (oldStart > 1, like git emits for
// edits below the file top): entry-only context above the added lines, so
// the mapping key lives only in HEAD and attribution must fall back to the
// HEAD walk instead of the in-hunk walk. Counts are computed so the
// fixture stays a faithful git artifact.
func buildSiblingDiffWindowed(oldStart int, context, added []string) string {
	var b strings.Builder
	b.WriteString("diff --git a/.uf/sibling-repos.yaml b/.uf/sibling-repos.yaml\n")
	b.WriteString("index 123..456 100644\n")
	b.WriteString("--- a/.uf/sibling-repos.yaml\n")
	b.WriteString("+++ b/.uf/sibling-repos.yaml\n")
	b.WriteString("@@ -" + strconv.Itoa(oldStart) + "," + strconv.Itoa(len(context)) +
		" +" + strconv.Itoa(oldStart) + "," + strconv.Itoa(len(context)+len(added)) + " @@\n")
	for _, l := range context {
		b.WriteString(" " + l + "\n")
	}
	for _, a := range added {
		b.WriteString("+" + a + "\n")
	}
	return b.String()
}

// siblingChurnCase is one row of the shared predicate corpus: the Go
// predicate (TestSiblingChurn) and the awk twin
// (TestSiblingChurnAwkParity) must agree on every row (design.md
// Decision 5).
type siblingChurnCase struct {
	name  string
	diff  string
	head  string
	avail bool
	want  bool
}

// siblingChurnCases is the shared corpus for the Go and awk predicates.
// Returned fresh each call so no case can mutate another's fixtures
// (CS-007, TC-004).
func siblingChurnCases() []siblingChurnCase {
	head := "siblings:\n  - name: example\n    url: https://example.com\n    local_paths:\n"
	sameLineHead := "siblings:\n  - name: example\n    url: https://example.com\n    local_paths: [x]\n"
	tagsHead := "siblings:\n  - name: example\n    url: https://example.com\n    tags:\n"
	churn := func(added ...string) string { return buildSiblingDiff(head, added) }
	return []siblingChurnCase{
		{name: "single plain scalar churn", diff: churn("       - /home/jay/projects/foo"), head: head, avail: true, want: true},
		{name: "multiple plain scalars churn", diff: churn("       - /tmp/a", "       - /tmp/b"), head: head, avail: true, want: true},
		{name: "varying indentation churn", diff: churn("       - /var/log/app", "        - /opt/data"), head: head, avail: true, want: true},
		{name: "quoted single churn", diff: churn("       - '/home/jay/my path'"), head: head, avail: true, want: true},
		{name: "quoted double churn", diff: churn(`       - "/home/jay/my path"`), head: head, avail: true, want: true},
		{name: "escaped single quote churn", diff: churn("       - 'it''s'"), head: head, avail: true, want: true},
		{name: "escaped double quote churn", diff: churn(`       - "a\"b"`), head: head, avail: true, want: true},
		{name: "multibyte scalar churn", diff: churn("       - /tmp/café"), head: head, avail: true, want: true},
		{name: "CRLF churn", diff: strings.ReplaceAll(churn("       - /tmp/crlf"), "\n", "\r\n"), head: head, avail: true, want: true},
		{name: "plain scalar at 4096 codepoint bound", diff: churn("       - " + strings.Repeat("é", 4096)), head: head, avail: true, want: true},
		{name: "single-quoted scalar at 4096 codepoint bound", diff: churn("       - '" + strings.Repeat("é", 4096) + "'"), head: head, avail: true, want: true},
		{name: "plain scalar over 4096 codepoints not churn", diff: churn("       - " + strings.Repeat("é", 4097)), head: head, avail: true, want: false},
		{name: "overlong scalar not churn", diff: churn("       - " + strings.Repeat("a", 4097)), head: head, avail: true, want: false},
		{
			name: "removed local_paths not churn",
			diff: buildSiblingDiff(head, nil) + "-       - /tmp/old\n",
			head: head, avail: true, want: false,
		},
		{name: "added name not churn", diff: churn("       - name: foo"), head: head, avail: true, want: false},
		{
			name: "added item under different key not churn",
			diff: buildSiblingDiff(tagsHead, []string{"       - tag1"}),
			head: tagsHead, avail: true, want: false,
		},
		{
			name: "unattributable added item not churn",
			diff: buildSiblingDiff("siblings: []\n", []string{"  - /tmp/orphan"}),
			head: "siblings: []\n", avail: true, want: false,
		},
		{name: "unobtainable diff not churn", diff: "", head: head, avail: false, want: false},
		{name: "no diff not churn", diff: "", head: head, avail: true, want: false},
		{
			name: "mixed diff not churn",
			diff: churn("       - /tmp/a", "       - name: evil"),
			head: head, avail: true, want: false,
		},
		{name: "empty scalar not churn", diff: churn("       - "), head: head, avail: true, want: false},
		{name: "control character not churn", diff: churn("       - \x01bad"), head: head, avail: true, want: false},
		{name: "C1 control not churn", diff: churn("       - /tmp/caf\xc2\x85bad"), head: head, avail: true, want: false},
		{name: "invalid UTF-8 not churn", diff: churn("       - /tmp/caf\xe9bad"), head: head, avail: true, want: false},
		{name: "anchor not churn", diff: churn("       - &anchor"), head: head, avail: true, want: false},
		{name: "flow collection not churn", diff: churn("       - [a, b]"), head: head, avail: true, want: false},
		{
			name: "local_paths same-line value not churn",
			diff: buildSiblingDiff(sameLineHead, []string{"       - /tmp/a"}),
			head: sameLineHead, avail: true, want: false,
		},
		// Divergent byte encodings: the awk twin's decoder must reject
		// exactly what Go's utf8.ValidString gate rejects (surrogates,
		// overlongs, over-range forms, truncations) and accept the valid
		// codepoint boundaries (DCF-FR-004).
		{name: "valid 4-byte scalar churn", diff: churn("       - /tmp/emoji-\xf0\x9f\x98\x80"), head: head, avail: true, want: true},
		{name: "4-byte scalar at U+10FFFF churn", diff: churn("       - \xf4\x8f\xbf\xbf"), head: head, avail: true, want: true},
		{name: "3-byte scalar at U+D7FF churn", diff: churn("       - \xed\x9f\xbf"), head: head, avail: true, want: true},
		{name: "single-quoted 4-byte scalar churn", diff: churn("       - '\xf0\x9f\x98\x80'"), head: head, avail: true, want: true},
		{name: "truncated 2-byte scalar not churn", diff: churn("       - /tmp/caf\xc3"), head: head, avail: true, want: false},
		{name: "truncated 3-byte scalar not churn", diff: churn("       - /tmp/caf\xe2\x82"), head: head, avail: true, want: false},
		{name: "truncated 4-byte scalar not churn", diff: churn("       - /tmp/caf\xf0\x9f\x98"), head: head, avail: true, want: false},
		{name: "surrogate scalar not churn", diff: churn("       - /tmp/caf\xed\xa0\x80bad"), head: head, avail: true, want: false},
		{name: "over-range scalar not churn", diff: churn("       - \xf4\x90\x80\x80"), head: head, avail: true, want: false},
		{name: "overlong 3-byte scalar not churn", diff: churn("       - \xe0\x81\x80"), head: head, avail: true, want: false},
		{name: "overlong 4-byte scalar not churn", diff: churn("       - \xf0\x81\x80\x80"), head: head, avail: true, want: false},
		{name: "double-quoted surrogate not churn", diff: churn("       - \"\xed\xa0\x80\""), head: head, avail: true, want: false},
		// HEAD-fallback attribution: git-realistic hunks that begin
		// mid-file (oldStart > 1) with entry-only context, so the mapping
		// key lives only in HEAD and the upward walk must attribute
		// through it — including the fail-closed arms (DCF-FR-004).
		{
			name: "HEAD fallback attributes below hunk context",
			diff: buildSiblingDiffWindowed(4, []string{"       - /tmp/base"}, []string{"       - /tmp/new"}),
			head: "siblings:\n  - name: example\n    local_paths:\n       - /tmp/base\n", avail: true, want: true,
		},
		{
			name: "HEAD fallback with head unavailable fail-closed",
			diff: buildSiblingDiffWindowed(4, []string{"       - /tmp/base"}, []string{"       - /tmp/new"}),
			head: "siblings:\n  - name: example\n    local_paths:\n       - /tmp/base\n", avail: false, want: false,
		},
		{
			name: "HEAD fallback finds non-local_paths key fail-closed",
			diff: buildSiblingDiffWindowed(2, []string{"       - /tmp/base"}, []string{"       - /tmp/new"}),
			head: "tags:\n       - /tmp/base\n", avail: true, want: false,
		},
		{
			name: "HEAD fallback reaches file start fail-closed",
			diff: buildSiblingDiffWindowed(2, []string{"       - /tmp/keep"}, []string{"       - /tmp/new"}),
			head: "       - /tmp/base\n       - /tmp/keep\n", avail: true, want: false,
		},
		{
			name: "new-file diff walks empty head fail-closed",
			diff: "diff --git a/.uf/sibling-repos.yaml b/.uf/sibling-repos.yaml\n" +
				"index 123..456 100644\n" +
				"--- a/.uf/sibling-repos.yaml\n" +
				"+++ b/.uf/sibling-repos.yaml\n" +
				"@@ -0,0 +1,1 @@\n" +
				"+       - /tmp/new-top\n",
			head: "", avail: true, want: false,
		},
		{
			name: "multi-hunk per-hunk oldStart churn",
			diff: buildSiblingDiff(
				"siblings:\n  - name: example\n    local_paths:\n       - /tmp/base\n       - /tmp/other\n",
				[]string{"       - /tmp/churn-one"},
			) + "@@ -5,1 +6,2 @@\n       - /tmp/other\n+       - /tmp/churn-two\n",
			head: "siblings:\n  - name: example\n    local_paths:\n       - /tmp/base\n       - /tmp/other\n", avail: true, want: true,
		},
	}
}

func TestSiblingChurn(t *testing.T) {
	for _, tc := range siblingChurnCases() {
		t.Run(tc.name, func(t *testing.T) {
			got := siblingChurnFromDiff(tc.diff, tc.head, tc.avail)
			if got != tc.want {
				t.Errorf("siblingChurnFromDiff(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestDirtyLinesSibling(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	dir := t.TempDir()
	gitRun(t, dir, "init", "-q")
	gitRun(t, dir, "config", "user.email", "test@test.com")
	gitRun(t, dir, "config", "user.name", "test")
	sibPath := filepath.Join(dir, ".uf", "sibling-repos.yaml")
	if err := os.MkdirAll(filepath.Dir(sibPath), 0755); err != nil {
		t.Fatal(err)
	}
	initial := "siblings:\n  - name: example\n    url: https://example.com\n    local_paths:\n"
	if err := os.WriteFile(sibPath, []byte(initial), 0644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "init")
	churnContent := initial + "      - /tmp/churn-path\n"
	if err := os.WriteFile(sibPath, []byte(churnContent), 0644); err != nil {
		t.Fatal(err)
	}
	out := gitRun(t, dir, "status", "--porcelain", "--untracked-files=all")
	// No chdir: the root-aware variant runs the predicate in dir (DCF-FR-007).
	if got := dirtyLinesForRoot(dir, out); len(got) != 0 {
		t.Errorf("dirtyLinesForRoot should drop sibling churn, got %q", got)
	}
	realContent := "siblings:\n  - name: example\n    url: https://changed.com\n    local_paths:\n"
	if err := os.WriteFile(sibPath, []byte(realContent), 0644); err != nil {
		t.Fatal(err)
	}
	out2 := gitRun(t, dir, "status", "--porcelain", "--untracked-files=all")
	if got := dirtyLinesForRoot(dir, out2); !slices.Equal(got, []string{"M .uf/sibling-repos.yaml"}) {
		t.Errorf("dirtyLinesForRoot should keep the real edit, got %q", got)
	}
}

// TestDirtyLinesSiblingRestoreFailed pins the restore-aware filter
// (DCF-FR-002 fail closed): once a restore attempt failed, the sibling
// line counts as work even when its content is churn; without the flag
// churn is dropped and real work survives.
func TestDirtyLinesSiblingRestoreFailed(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	base := "siblings:\n  - name: example\n    url: https://example.com\n    local_paths:\n"
	tests := []struct {
		name          string
		restoreFailed bool
		realEdit      bool
		want          []string
	}{
		{name: "failed restore keeps sibling churn as work", restoreFailed: true, want: []string{"M .uf/sibling-repos.yaml"}},
		{name: "successful restore drops sibling churn", restoreFailed: false, want: nil},
		{name: "failed restore keeps churn beside real work", restoreFailed: true, realEdit: true, want: []string{"M .uf/sibling-repos.yaml", "?? wip.txt"}},
		{name: "successful restore drops churn, keeps real work", restoreFailed: false, realEdit: true, want: []string{"?? wip.txt"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			gitRun(t, dir, "init", "-q")
			gitRun(t, dir, "config", "user.email", "test@test.com")
			gitRun(t, dir, "config", "user.name", "test")
			sibPath := filepath.Join(dir, ".uf", "sibling-repos.yaml")
			if err := os.MkdirAll(filepath.Dir(sibPath), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sibPath, []byte(base), 0644); err != nil {
				t.Fatal(err)
			}
			gitRun(t, dir, "add", ".")
			gitRun(t, dir, "commit", "-q", "-m", "init")
			if err := os.WriteFile(sibPath, []byte(base+"      - /tmp/churn\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if tc.realEdit {
				if err := os.WriteFile(filepath.Join(dir, "wip.txt"), []byte("wip\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			out := gitRun(t, dir, "status", "--porcelain", "--untracked-files=all")
			got := dirtyLinesForRootWithRestore(dir, out, tc.restoreFailed)
			if !slices.Equal(got, tc.want) {
				t.Errorf("dirtyLinesForRootWithRestore(restoreFailed=%v) = %q, want %q", tc.restoreFailed, got, tc.want)
			}
		})
	}
}

// TestVerifySiblingPathBranches pins every deterministic branch of the
// Go-side path-safety check (DCF-FR-007), including the containment
// catch that survives without a separate ".." scan.
func TestVerifySiblingPathBranches(t *testing.T) {
	newRoot := func(t *testing.T) string {
		t.Helper()
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, ".uf"), 0o755); err != nil {
			t.Fatal(err)
		}
		return root
	}
	putSibling := func(t *testing.T, root, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, siblingFile), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name    string
		setup   func(t *testing.T) string
		wantErr string
	}{
		{
			name:    "missing root",
			setup:   func(t *testing.T) string { return filepath.Join(t.TempDir(), "gone") },
			wantErr: "resolve root",
		},
		{
			name:    "missing sibling file",
			setup:   func(t *testing.T) string { return newRoot(t) },
			wantErr: "lstat sibling file",
		},
		{
			name: "symlinked sibling file",
			setup: func(t *testing.T) string {
				root := newRoot(t)
				outside := filepath.Join(t.TempDir(), "outside.yaml")
				if err := os.WriteFile(outside, []byte("evil\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(root, siblingFile)); err != nil {
					t.Fatal(err)
				}
				return root
			},
			wantErr: "sibling file is symlink",
		},
		{
			name: "sibling file outside root via .uf symlink",
			setup: func(t *testing.T) string {
				root := t.TempDir()
				outside := t.TempDir()
				// The sibling file lives directly in the symlink target: root/.uf
				// resolves to outside, so root/.uf/sibling-repos.yaml resolves to
				// outside/sibling-repos.yaml, which the containment check must
				// reject as outside root.
				if err := os.WriteFile(filepath.Join(outside, "sibling-repos.yaml"), []byte("siblings: []\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(root, ".uf")); err != nil {
					t.Fatal(err)
				}
				return root
			},
			wantErr: "sibling file outside root",
		},
		{
			name: "sibling path is a directory",
			setup: func(t *testing.T) string {
				root := newRoot(t)
				if err := os.Mkdir(filepath.Join(root, siblingFile), 0o755); err != nil {
					t.Fatal(err)
				}
				return root
			},
			wantErr: "sibling file not regular",
		},
		{
			name: "clean checkout",
			setup: func(t *testing.T) string {
				root := newRoot(t)
				putSibling(t, root, "siblings: []\n")
				return root
			},
			wantErr: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := tc.setup(t)
			err := verifySiblingPath(root)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("verifySiblingPath = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("verifySiblingPath = %v, want error containing %q", err, tc.wantErr)
			}
		})
	}
}

// TestScalarGrammarHelpers pins the Go grammar helpers directly (DCF-FR-004):
// charset, indicator prefixes, escapes, controls, and the 4096-codepoint
// bound. The helpers are the Go twin of the awk program's grammar
// functions; predicate-level parity is TestSiblingChurnAwkParity's charge.
func TestScalarGrammarHelpers(t *testing.T) {
	plain := []struct {
		in   string
		want bool
	}{
		{"/tmp/local-path", true},
		{"  /tmp/indented", true},
		{"/tmp/trailing  ", true},
		{"/tmp/a:b", true},
		{"", false},
		{"name: value", false},
		{"local_paths:", false},
		{"- /tmp/a", false},
		{"? /tmp/a", false},
		{": /tmp/a", false},
		{"<<", false},
		{"*alias", false},
		{"&anchor", false},
		{"!tag", false},
		{"%directive", false},
		{"@var", false},
		{"`cmd`", false},
		{"{a: b}", false},
		{"[a, b]", false},
		{"  [a, b]  ", false},
		{"#comment", false},
		{"|block", false},
		{">fold", false},
		{"\x01bad", false},
		{"\x7fdel", false},
		{"caf\xc2\x85\xc3\xa9", false},
		{strings.Repeat("a", 4096), true},
		{strings.Repeat("a", 4097), false},
		{strings.Repeat("é", 4096), true},
		{strings.Repeat("é", 4097), false},
		// The helper decodes invalid bytes as U+FFFD, which is not a
		// control: the diff-level utf8.ValidString check (DCF-FR-004) is
		// what rejects invalid UTF-8, so this documents helper-level
		// behavior, not churn.
		{"/tmp/\xff", true},
	}
	single := []struct {
		in   string
		want bool
	}{
		{"'/home/jay/my path'", true},
		{"'it''s'", true},
		{"''''", true},
		{"''", false},
		{"'", false},
		{"'unclosed", false},
		{"it's'", false},
		{"'it's'", false},
		{"'a\\b'", true},
		{"'a\nb'", false},
		{"'a\x7fb'", false},
		{"'" + strings.Repeat("é", 4096) + "'", true},
		{"'" + strings.Repeat("é", 4097) + "'", false},
	}
	double := []struct {
		in   string
		want bool
	}{
		{`"/home/jay/my path"`, true},
		{`"a\"b"`, true},
		{`"a\\b"`, true},
		{`"a\nb"`, false},
		{`""`, false},
		{`"`, false},
		{`"unclosed`, false},
		{`a"b"`, false},
		{`"a"b"`, false},
		{"\"a\x7fb\"", false},
		{`"` + strings.Repeat("é", 4096) + `"`, true},
		{`"` + strings.Repeat("é", 4097) + `"`, false},
	}
	for _, tc := range plain {
		if got := isPlainScalar(tc.in); got != tc.want {
			t.Errorf("isPlainScalar(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	for _, tc := range single {
		if got := isSingleQuotedScalar(tc.in); got != tc.want {
			t.Errorf("isSingleQuotedScalar(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	for _, tc := range double {
		if got := isDoubleQuotedScalar(tc.in); got != tc.want {
			t.Errorf("isDoubleQuotedScalar(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
