package dispatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRestoreSiblingScriptContent(t *testing.T) {
	cases := []struct {
		gitC      string
		didMid    string
		isOverlay bool
		isUpkeep  bool
	}{
		{"", "", false, false},
		{`-C "$o" `, siblingDidOverlay, true, false},
		{"", siblingDidUpkeep, false, true},
	}
	for _, tc := range cases {
		s := restoreSiblingScript(tc.gitC, tc.didMid)
		// Must embed awk program via head_file
		if !strings.Contains(s, `[ -e "$root/.uf/sibling-repos.yaml" ] && realpath "$root/.uf/sibling-repos.yaml"`) {
			t.Errorf("gitC %q missing path-safety realpath", tc.gitC)
		}
		// fixed git invocations
		if !strings.Contains(s, "git "+tc.gitC+"diff HEAD -- "+siblingFile) {
			t.Errorf("gitC %q missing diff invocation: %q", tc.gitC, s)
		}
		if !strings.Contains(s, "git "+tc.gitC+"show HEAD:"+siblingFile) {
			t.Errorf("gitC %q missing show invocation", tc.gitC)
		}
		if !strings.Contains(s, "git "+tc.gitC+"checkout HEAD -- "+siblingFile) {
			t.Errorf("gitC %q missing checkout", tc.gitC)
		}
		if strings.Contains(s, "git clean") {
			t.Errorf("gitC %q must not contain git clean", tc.gitC)
		}
		if !strings.Contains(s, `sibling restore verification failed: $root: verification:`) {
			t.Errorf("gitC %q missing verification provenance", tc.gitC)
		}
		if !strings.Contains(s, `sibling restore re-verification failed: $root: re-verification:`) {
			t.Errorf("gitC %q missing re-verification provenance", tc.gitC)
		}
		if !strings.Contains(s, `sibling restore: $root: restored: predicate true`) {
			t.Errorf("gitC %q missing success provenance", tc.gitC)
		}
		if !strings.Contains(s, `sibling restore: $root: predicate false`) {
			t.Errorf("gitC %q missing predicate false provenance", tc.gitC)
		}
		if !strings.Contains(s, `predicate: unobtainable diff`) {
			t.Errorf("gitC %q missing unobtainable diff provenance", tc.gitC)
		}
		// awk specifics
		if !strings.Contains(s, "head_file") || !strings.Contains(s, "head_available") {
			t.Errorf("gitC %q missing awk head handling", tc.gitC)
		}
		if !strings.Contains(s, "AWK_EOF") {
			t.Errorf("gitC %q missing AWK heredoc", tc.gitC)
		}
		if !strings.Contains(s, siblingFile) {
			t.Errorf("gitC %q missing siblingFile", tc.gitC)
		}
		// No interpolation of diff content
		if strings.Contains(s, "eval ") {
			t.Errorf("gitC %q contains eval, violates DCF-FR-008", tc.gitC)
		}
		if tc.isOverlay {
			if !strings.Contains(s, "OV did") || !strings.Contains(s, "restore sibling churn") {
				t.Errorf("overlay variant missing OV did provenance")
			}
		} else {
			if strings.Contains(s, "OV did") {
				t.Errorf("root variant must not contain OV did")
			}
		}
		if tc.isUpkeep {
			if !strings.Contains(s, "UK did restore sibling churn") {
				t.Errorf("upkeep variant missing UK did provenance")
			}
		} else if strings.Contains(s, "UK did") {
			t.Errorf("non-upkeep variant must not contain UK did")
		}
		// macOS's BSD realpath has no -e: every resolution site must use the
		// existence test, and none may fall back to -e.
		if !strings.Contains(s, `expected=$({ [ -e "$root" ] && realpath "$root"; }`) {
			t.Errorf("gitC %q missing verification expected", tc.gitC)
		}
		if strings.Contains(s, "realpath -e") {
			t.Errorf("gitC %q uses realpath -e, which macOS's realpath lacks", tc.gitC)
		}
		// Ensure re-verification uses same checks as initial (outside root, not regular, contains ..)
		if !strings.Contains(s, `expected2=$({ [ -e "$root" ] && realpath "$root"; }`) {
			t.Errorf("gitC %q missing re-verification expected2", tc.gitC)
		}
		if !strings.Contains(s, `[ -f "$orig2" ]`) {
			t.Errorf("gitC %q missing re-verification regular file check", tc.gitC)
		}
		if !strings.Contains(s, `case "$orig2"`) {
			t.Errorf("gitC %q missing re-verification .. check", tc.gitC)
		}
		// Ensure no simple realpath check without provenance remains
		if strings.Contains(s, `realpath "$root/.uf/sibling-repos.yaml" >/dev/null 2>&1 || echo "sibling restore re-verification failed: $root: re-verification: substituted"`) {
			t.Errorf("gitC %q contains old weak re-verification", tc.gitC)
		}
	}
	// Shared awk program check: both variants share same awk
	if restoreSiblingScript("", "") == restoreSiblingScript(`-C "$o" `, siblingDidOverlay) {
		t.Errorf("variants should differ due to gitC and OV did")
	}
	// But awk core should be shared: extract awk program substring
	s1 := restoreSiblingScript("", "")
	s2 := restoreSiblingScript(`-C "$o" `, siblingDidOverlay)
	// Find AWK_EOF block
	extract := func(s string) string {
		start := strings.Index(s, "<<'AWK_EOF'")
		if start == -1 {
			return ""
		}
		end := strings.Index(s[start:], "\nAWK_EOF\n")
		if end == -1 {
			return s[start:]
		}
		return s[start : start+end]
	}
	a1 := extract(s1)
	a2 := extract(s2)
	// The awk program itself (after heredoc) should be identical (except root var)
	// We check that core functions exist in both
	for _, need := range []string{"is_plain", "is_single_quoted", "is_double_quoted", "parse_added_entry", "is_mapping_key"} {
		if !strings.Contains(a1, need) || !strings.Contains(a2, need) {
			t.Errorf("awk program missing %s", need)
		}
	}
	// Ensure both contain same scalar grammar markers
	if !strings.Contains(a1, "has_control") || !strings.Contains(a2, "has_control") {
		t.Errorf("awk missing has_control")
	}
}

func runAwkPredicate(t *testing.T, diffText, headText string, headAvailable bool) bool {
	t.Helper()
	tmpDiff := filepath.Join(t.TempDir(), "diff")
	tmpHead := filepath.Join(t.TempDir(), "head")
	if err := os.WriteFile(tmpDiff, []byte(diffText), 0644); err != nil {
		t.Fatalf("write diff: %v", err)
	}
	if err := os.WriteFile(tmpHead, []byte(headText), 0644); err != nil {
		t.Fatalf("write head: %v", err)
	}
	avail := "0"
	if headAvailable {
		avail = "1"
	}
	cmd := exec.Command("awk", "-v", "head_file="+tmpHead, "-v", "head_available="+avail, "-v", `root=.`, "-f", "-", tmpDiff)
	// C locale keeps the program's byte-level UTF-8 decoding deterministic
	// regardless of the host locale.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.Stdin = strings.NewReader(siblingChurnAwkProgram)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return err == nil
}

func TestSiblingChurnAwkParity(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	for _, tc := range siblingChurnCases() {
		t.Run(tc.name, func(t *testing.T) {
			got := runAwkPredicate(t, tc.diff, tc.head, tc.avail)
			if got != tc.want {
				t.Errorf("awk parity %q: got %v want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestParseInspectSibling(t *testing.T) {
	// Dirty sibling should be parsed as left
	in := parseInspect("branch\tmain\ndirty\t M .uf/sibling-repos.yaml\nodirty\t/o/.uf/work\t M .uf/sibling-repos.yaml\n")
	if len(in.left) != 2 {
		t.Fatalf("left = %q want 2", in.left)
	}
	if !strings.Contains(strings.Join(in.left, "|"), "uncommitted") {
		t.Errorf("left = %q", in.left)
	}
	// Clean inspection (after restore) has no dirty sibling
	in2 := parseInspect("branch\tmain\n")
	if len(in2.left) != 0 {
		t.Errorf("clean left = %q want empty", in2.left)
	}
	// Ensure parseInspect still handles overlay sibling correctly
	in3 := parseInspect("branch\tfeat/x\ndirty\t?? wip.txt\nodirty\t/h/p/acme@oak/.uf/fullsend\t M .uf/sibling-repos.yaml\n")
	found := false
	for _, l := range in3.left {
		if strings.Contains(l, ".uf/fullsend") && strings.Contains(l, "sibling-repos.yaml") {
			found = true
		}
	}
	if !found {
		t.Errorf("overlay sibling not parsed: %q", in3.left)
	}
}

func TestParseOverlaysSibling(t *testing.T) {
	// Simulate overlaysScript output with sibling restore did
	out := "OV at\ta/.uf/agents\nOV did\ta/.uf/agents\trestore sibling churn in a/.uf/agents\trestore sibling churn\nOV at\tb/.uf/dirty\nOV left\tb/.uf/dirty\t1 uncommitted\n"
	u, each := parseOverlays(out, false)
	if !strings.Contains(strings.Join(u.Did, "|"), "restore sibling churn") {
		t.Errorf("u.Did = %q missing sibling restore", u.Did)
	}
	if _, ok := each["a/.uf/agents"]; !ok {
		t.Errorf("each missing a/.uf/agents: %v", each)
	}
	if each["a/.uf/agents"].String() != "restore sibling churn" {
		t.Errorf("each a/.uf/agents = %q want restore sibling churn", each["a/.uf/agents"].String())
	}
	// Upkeep script variant with sibling
	upkeepOut := "UK state\tmain\t0\t0\nUK did\trestore sibling churn\nUK work\tmain\t0\t0\n"
	ur, _ := parseUpkeep(upkeepOut)
	if !strings.Contains(strings.Join(ur.Did, "|"), "restore sibling churn") {
		t.Errorf("upkeep did = %q missing sibling", ur.Did)
	}
}

// TestSiblingRestoreEmbeddedInScripts asserts the four shell paths embed
// the sibling restore ahead of the dirty count that would otherwise flag
// the churn (tasks 3.1-3.4): inspection, overlay sync, the overlay sweep,
// and checkout upkeep.
func TestSiblingRestoreEmbeddedInScripts(t *testing.T) {
	rootRestore := restoreSiblingScript("", "")
	ukRestore := restoreSiblingScript("", siblingDidUpkeep)
	overlayRestore := restoreSiblingScript(`-C "$o" `, siblingDidOverlay)
	scripts := []struct {
		name        string
		script      string
		restore     string
		countMarker string
	}{
		{"inspectScript", inspectScript("/tmp/checkout", "", time.Time{}), rootRestore, "git status --porcelain --untracked-files=all | "},
		{"overlaySyncScript", overlaySyncScript("/tmp/checkout"), overlayRestore, "uncommitted changes"},
		{"upkeepScript", upkeepScript("/tmp/checkout", true), ukRestore, "dirty=$(git status --porcelain"},
		{"overlaysScript", overlaysScript("/tmp/checkout", nil, true, ""), overlayRestore, `n=$(git -C "$o" status --porcelain`},
	}
	for _, tc := range scripts {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(tc.script, tc.restore) {
				t.Fatalf("%s does not embed the sibling restore script", tc.name)
			}
			ri := strings.Index(tc.script, "sibling restore")
			ci := strings.Index(tc.script, tc.countMarker)
			if ri == -1 || ci == -1 || ri > ci {
				t.Errorf("%s: restore (at %d) must precede the count (at %d)", tc.name, ri, ci)
			}
			if strings.Contains(tc.script, "git clean -fdq -- "+siblingFile) {
				t.Errorf("%s: git clean must never target the sibling file", tc.name)
			}
			if strings.Contains(tc.script, "eval ") {
				t.Errorf("%s: contains eval, violates DCF-FR-008", tc.name)
			}
		})
	}
	// inspectScript's per-overlay loop must also restore before the odirty count.
	s := inspectScript("/tmp/checkout", "", time.Time{})
	if !strings.Contains(s, overlayRestore) {
		t.Errorf("inspectScript does not embed the overlay variant of the sibling restore")
	}
	if oi := strings.Index(s, "odirty"); oi == -1 || strings.LastIndex(s, "sibling restore") > oi {
		t.Errorf("inspectScript: overlay restore must precede the odirty count")
	}
	// The upkeep provenance rides inside the restore's success arm, so it
	// is emitted exactly when a restore happened (design.md Decision 6).
	if s := upkeepScript("/tmp/checkout", false); !strings.Contains(s, `restored: predicate true"; echo "UK did restore sibling churn"`) {
		t.Errorf("upkeepScript must emit the UK did from the restore success arm:\n%s", s)
	}
}

// TestSiblingRestoreScriptPortable pins the two GNU-isms that broke the
// restore on macOS (BSD awk, BSD realpath) so they cannot creep back in
// on a Linux-only edit: BSD awk reads `0x7F` as `0` concatenated with an
// unset variable, turning every byte comparison into a string comparison,
// and BSD realpath has no -e flag.
func TestSiblingRestoreScriptPortable(t *testing.T) {
	if strings.Contains(siblingChurnAwkProgram, "0x") || strings.Contains(siblingChurnAwkProgram, "0X") {
		t.Errorf("awk program uses a hex literal; BSD awk does not parse them, write it in decimal")
	}
	for _, gitC := range []string{"", `-C "$o" `} {
		if s := restoreSiblingScript(gitC, ""); strings.Contains(s, "realpath -") {
			t.Errorf("gitC %q: restore script passes a flag to realpath; BSD realpath takes none portable with GNU", gitC)
		}
	}
}

// TestSiblingChurnAwkProgramDecimalOnly keeps the awk program runnable
// under macOS's BSD awk, which reads 0x7F as 0 followed by a variable
// named x7F. gawk and mawk accept hex, so only this check catches a hex
// constant on Linux CI.
func TestSiblingChurnAwkProgramDecimalOnly(t *testing.T) {
	if hex := regexp.MustCompile(`\b0[xX][0-9A-Fa-f]+\b`).FindAllString(siblingChurnAwkProgram, -1); len(hex) > 0 {
		t.Fatalf("awk program has hex constants %v; BSD awk on macOS can't read them, write them in decimal", hex)
	}
}

// TestSiblingChurnAwkPrefixLengths keeps every awk prefix check honest:
// substr(s, 1, N) compared with a string literal only ever matches when N
// is the literal's length. A short N (once 9 for the 10-byte
// "diff --git") turns the check into one that can never be true.
func TestSiblingChurnAwkPrefixLengths(t *testing.T) {
	re := regexp.MustCompile(`substr\([a-zA-Z_]+, 1, (\d+)\) [!=]= "((?:[^"\\]|\\.)*)"`)
	matches := re.FindAllStringSubmatch(siblingChurnAwkProgram, -1)
	if len(matches) == 0 {
		t.Fatal("found no substr prefix checks; the pattern no longer fits the awk program")
	}
	for _, m := range matches {
		lit := strings.NewReplacer(`\\`, `\`, `\"`, `"`, `\t`, "\t").Replace(m[2])
		if want := strconv.Itoa(len(lit)); m[1] != want {
			t.Errorf("%s: compares %s bytes with a %s-byte literal", m[0], m[1], want)
		}
	}
}
