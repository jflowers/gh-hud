package shellquote

import (
	"os/exec"
	"testing"
)

// TestQuote_ExactPOSIXForms locks the exact text Quote returns for the
// inputs the shell-quote spec calls out: plain and spaced strings, an
// embedded single quote, the hostile metacharacter string, the empty
// string, and a newline. Every row is a form a POSIX shell reads as one
// word (spec shell-quote-FR-001).
func TestQuote_ExactPOSIXForms(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "plain", "'plain'"},
		{"spaced", "a b", "'a b'"},
		{"embedded single quote", "a'b", `'a'\''b'`},
		{"hostile metacharacters", "EVIL') ;; *) echo pwned", `'EVIL'\'') ;; *) echo pwned'`},
		{"empty string", "", "''"},
		{"newline", "two\nlines", "'two\nlines'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Quote(tc.in); got != tc.want {
				t.Errorf("Quote(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestQuote_HostileInputStaysInertInBash proves the escape against a
// real shell, not just against expected strings: bash evaluates a
// printf carrying the quoted hostile word, and the output must be the
// input verbatim. If the quoting ever broke, the echo command inside
// the input would run and its output would surface here, failing the
// exact comparison. The check skips, rather than fails, under
// short-test mode or where bash is missing (spec shell-quote-FR-001).
func TestQuote_HostileInputStaysInertInBash(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a subprocess")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash isn't installed")
	}
	hostile := "EVIL') ;; *) echo pwned"
	script := "printf %s " + Quote(hostile)
	out, err := exec.Command(bash, "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("bash -c %q: %v: %s", script, err, out)
	}
	if string(out) != hostile {
		t.Errorf("bash printed %q, want the input %q verbatim", out, hostile)
	}
}

// TestQuoteTilde_ExactForms locks the exact text QuoteTilde returns: a
// bare tilde stays unquoted so a shell expands it to the home
// directory, a leading tilde slash keeps only that prefix unquoted, and
// every other input is quoted exactly as Quote quotes it (spec
// shell-quote-FR-002).
func TestQuoteTilde_ExactForms(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"bare tilde", "~", "~"},
		{"tilde slash spaced", "~/a b", "~/'a b'"},
		{"tilde slash path", "~/a b/c", "~/'a b/c'"},
		{"tilde slash embedded quote", `~/it's`, `~/'it'\''s'`},
		{"absolute", "/abs", "'/abs'"},
		{"absolute path", "/abs/path", "'/abs/path'"},
		{"tilde user", "~user/x", "'~user/x'"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := QuoteTilde(tc.in); got != tc.want {
				t.Errorf("QuoteTilde(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
