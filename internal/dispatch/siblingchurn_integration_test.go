package dispatch

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// trackSibling commits the sibling file at content in repo.
func trackSibling(t *testing.T, repo, content string) {
	t.Helper()
	p := filepath.Join(repo, siblingFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("mkdir sibling: %v", err)
	}
	writeFile(t, p, content)
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-q", "-m", "sibling baseline")
}

func siblingBaseContent() string {
	return "siblings:\n  - name: example\n    url: https://example.com\n    local_paths:\n      - /tmp/base\n"
}

// TestPreflightRestoresSiblingChurn verifies preflight with churn-only file passes and restores.
func TestPreflightRestoresSiblingChurn(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")

	// Add upstream commit to give fast-forward target.
	writeFile(t, filepath.Join(upstream, "b.txt"), "two\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "c2")

	// Churn: add purely local_paths entry.
	churn := base + "      - /tmp/churn-one\n"
	writeFile(t, filepath.Join(work, siblingFile), churn)

	// DirtyLines before preflight should drop siblingChurn.
	rawStatus := gitRun(t, work, "status", "--porcelain", "--untracked-files=all")
	if got := dirtyLinesForRoot(work, rawStatus); len(got) != 0 {
		t.Fatalf("dirtyLinesForRoot should drop sibling churn, got %q", got)
	}
	if !siblingChurn(work) {
		t.Fatalf("siblingChurn should be true for churn-only diff")
	}

	d := newTestDispatcher(t, "refuse")
	if _, err := d.preflight(context.Background(), d.localMachine(), work, TaskIssue, "acme/r#1"); err != nil {
		t.Fatalf("preflight with sibling churn should pass: %v", err)
	}

	if b, _ := os.ReadFile(filepath.Join(work, siblingFile)); string(b) != base {
		t.Errorf("sibling file not restored: got %q want %q", string(b), base)
	}
	if _, err := os.Stat(filepath.Join(work, "b.txt")); err != nil {
		t.Errorf("not fast-forwarded after preflight: %v", err)
	}
}

// TestPreflightRefusesRealSiblingEdit verifies preflight refuses real sibling edits.
func TestPreflightRefusesRealSiblingEdit(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")

	// Real edit: change url (non-local_paths).
	realEdit := "siblings:\n  - name: example\n    url: https://changed.example.com\n    local_paths:\n      - /tmp/base\n"
	writeFile(t, filepath.Join(work, siblingFile), realEdit)

	if siblingChurn(work) {
		t.Fatalf("siblingChurn should be false for real edit")
	}
	rawStatus := gitRun(t, work, "status", "--porcelain", "--untracked-files=all")
	if got := dirtyLinesForRoot(work, rawStatus); len(got) == 0 {
		t.Fatalf("dirtyLinesForRoot should keep real edit, got empty")
	}

	d := newTestDispatcher(t, "refuse")
	_, err := d.preflight(context.Background(), d.localMachine(), work, TaskRebase, "acme/r#2")
	if err == nil || !strings.Contains(err.Error(), "dirty checkout") {
		t.Fatalf("want dirty refusal for real sibling edit, got %v", err)
	}

	if b, _ := os.ReadFile(filepath.Join(work, siblingFile)); string(b) != realEdit {
		t.Errorf("real edit lost after refusal: %q", string(b))
	}
}

// TestPreflightRefusesSymlinkedSibling verifies symlink is never restored and stays as work.
func TestPreflightRefusesSymlinkedSibling(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")

	// Replace sibling file with symlink to outside.
	outside := filepath.Join(t.TempDir(), "outside.yaml")
	if err := os.WriteFile(outside, []byte("evil\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sibPath := filepath.Join(work, siblingFile)
	if err := os.Remove(sibPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, sibPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if err := verifySiblingPath(work); err == nil {
		t.Fatalf("verifySiblingPath should fail for symlink")
	}
	if siblingChurn(work) {
		t.Fatalf("siblingChurn should be false for symlinked file")
	}

	rawStatus := gitRun(t, work, "status", "--porcelain", "--untracked-files=all")
	if got := dirtyLinesForRoot(work, rawStatus); len(got) == 0 {
		t.Fatalf("dirtyLinesForRoot should keep symlink, got empty: raw %q", rawStatus)
	}

	d := newTestDispatcher(t, "refuse")
	_, err := d.preflight(context.Background(), d.localMachine(), work, TaskIssue, "acme/r#3")
	if err == nil || !strings.Contains(err.Error(), "dirty checkout") {
		t.Fatalf("want dirty refusal for symlink, got %v", err)
	}

	// Ensure symlink still there and not restored to regular file.
	if fi, err := os.Lstat(sibPath); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink should remain after refused preflight: fi %v err %v", fi, err)
	}
}

// TestOverlaySweepRestoresSiblingChurn mirrors TestDeweyCacheChurnInOverlay for sibling file.
func TestOverlaySweepRestoresSiblingChurn(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	_, work := setupClone(t)
	overlayUp, overlay := setupOverlay(t, work)

	base := siblingBaseContent()
	trackSibling(t, overlayUp, base)
	gitRun(t, overlay, "pull", "-q", "--ff-only")

	// Advance overlay upstream to have fast-forward work.
	writeFile(t, filepath.Join(overlayUp, ".opencode", "cmd.md"), "v2\n")
	gitRun(t, overlayUp, "commit", "-q", "-am", "o2")

	// Churn in overlay: purely added local_paths.
	churn := base + "      - /tmp/overlay-churn\n"
	writeFile(t, filepath.Join(overlay, siblingFile), churn)

	d := newTestDispatcher(t, "refuse")
	ctx := context.Background()

	if in := d.inspect(ctx, d.localMachine(), Record{Dir: work}); len(in.left) != 0 {
		t.Fatalf("overlay sibling churn counted as left work: %q", in.left)
	}

	if err := d.syncOverlays(ctx, d.localMachine(), work); err != nil {
		t.Fatalf("syncOverlays with sibling churn: %v", err)
	}

	if b, _ := os.ReadFile(filepath.Join(overlay, siblingFile)); string(b) != base {
		t.Errorf("overlay sibling not restored: %q", string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(work, ".opencode", "cmd.md")); string(b) != "v2\n" {
		t.Errorf("overlay not fast-forwarded: %q", string(b))
	}

	// Churn next to real edit should still refuse and keep edit.
	writeFile(t, filepath.Join(overlay, siblingFile), churn)
	writeFile(t, filepath.Join(overlay, ".opencode", "cmd.md"), "my edit\n")
	if err := d.syncOverlays(ctx, d.localMachine(), work); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("want refusal for real edit next to churn, got %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(overlay, ".opencode", "cmd.md")); string(b) != "my edit\n" {
		t.Errorf("real edit lost after refusal: %q", string(b))
	}
}

// TestOverlaysScriptSiblingFastForward exercises overlaysScript directly for sibling churn vs real edit.
func TestOverlaysScriptSiblingFastForward(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	base := siblingBaseContent()
	upstream := t.TempDir()
	if err := os.MkdirAll(filepath.Join(upstream, ".opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, upstream, "init", "-b", "main")
	trackSibling(t, upstream, base)

	ghwsRoot := filepath.Join(t.TempDir(), "ghws")
	overlayDir := filepath.Join(ghwsRoot, "ws", ".uf", "agents")
	if err := os.MkdirAll(filepath.Dir(overlayDir), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, ghwsRoot, "init", "-q")
	gitRun(t, ghwsRoot, "clone", "-q", upstream, overlayDir)

	// Create fast-forward behind: advance upstream
	writeFile(t, filepath.Join(upstream, "next.txt"), "next\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "next")

	// Churn-only in overlay
	churn := base + "      - /tmp/fastfwd-churn\n"
	writeFile(t, filepath.Join(overlayDir, siblingFile), churn)

	script := overlaysScript(ghwsRoot, nil, false, "")
	cmd := exec.Command("bash", "-c", script)
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("overlaysScript churn: %v\n%s", err, out.String())
	}
	u, each := parseOverlays(out.String(), false)

	// Should fast-forward and have did entries, no left for this overlay
	if len(u.Left) != 0 {
		// Fast-forward may be reported as left if other conditions; but churn alone should not be left.
		// Ensure our overlay is not left for uncommitted.
		for _, l := range u.Left {
			if strings.Contains(l, "uncommitted") {
				t.Fatalf("churn-only overlay should not be left for uncommitted, got %v, each %v out %q", u.Left, each, out.String())
			}
		}
	}
	if b, _ := os.ReadFile(filepath.Join(overlayDir, siblingFile)); string(b) != base {
		t.Errorf("overlaysScript should restore churn: got %q want %q", string(b), base)
	}
	if behind := strings.TrimSpace(gitRun(t, overlayDir, "rev-list", "--count", "HEAD..@{u}")); behind != "0" {
		t.Errorf("overlay not fast-forwarded, behind %q", behind)
	}

	// Now real edit case: should stay left with uncommitted.
	realEdit := "siblings:\n  - name: example\n    url: https://evil.com\n    local_paths:\n      - /tmp/base\n"
	writeFile(t, filepath.Join(overlayDir, siblingFile), realEdit)
	// Need to re-bump upstream for second check
	writeFile(t, filepath.Join(upstream, "next2.txt"), "next2\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "next2")
	gitRun(t, overlayDir, "fetch", "-q", "origin")

	script2 := overlaysScript(ghwsRoot, nil, false, "")
	cmd2 := exec.Command("bash", "-c", script2)
	var out2 strings.Builder
	cmd2.Stdout = &out2
	cmd2.Stderr = &out2
	_ = cmd2.Run()
	u2, _ := parseOverlays(out2.String(), false)
	foundLeft := false
	for _, l := range u2.Left {
		if strings.Contains(l, "uncommitted") {
			foundLeft = true
		}
	}
	if !foundLeft {
		t.Fatalf("real edit overlay should stay left with uncommitted, got %v out %q", u2.Left, out2.String())
	}
	if b, _ := os.ReadFile(filepath.Join(overlayDir, siblingFile)); string(b) != realEdit {
		t.Errorf("real edit should not be restored, got %q", string(b))
	}
}

// TestSiblingRestorePostReverification ensures substitution between verify and restore is caught.
func TestSiblingRestorePostReverification(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	dir := t.TempDir()
	gitRun(t, dir, "init", "-b", "main")
	gitRun(t, dir, "config", "user.email", "test@test.com")
	gitRun(t, dir, "config", "user.name", "test")
	base := siblingBaseContent()
	p := filepath.Join(dir, siblingFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(base), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, dir, "add", ".")
	gitRun(t, dir, "commit", "-q", "-m", "init")

	// Initial verification passes.
	if err := verifySiblingPath(dir); err != nil {
		t.Fatalf("initial verify: %v", err)
	}

	// Simulate substitution: replace file with symlink after verification.
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("pwned"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, p); err != nil {
		t.Fatal(err)
	}

	// Re-verification should fail.
	if err := verifySiblingPath(dir); err == nil {
		t.Fatalf("post-restore re-verification should fail for substituted symlink")
	}

	// Restore script must contain re-verification step.
	s := restoreSiblingScript("", "")
	if !strings.Contains(s, "re-verification") {
		t.Fatalf("restore script missing re-verification: %q", s)
	}
}

// TestRestoreSiblingScriptShellExecution verifies shell execution of restoreSiblingScript in both -C variants.
func TestRestoreSiblingScriptShellExecution(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	base := siblingBaseContent()
	churn := base + "      - /tmp/churn-one\n"
	realEdit := "siblings:\n  - name: example\n    url: https://changed.example.com\n    local_paths:\n      - /tmp/base\n"

	for _, gitC := range []string{"", "-C \"$o\" "} {
		t.Run("gitC="+gitC, func(t *testing.T) {
			didMid := ""
			if gitC != "" {
				didMid = siblingDidOverlay
			}
			// Churn-only → restored + success provenance on stderr.
			t.Run("churn", func(t *testing.T) {
				dir := t.TempDir()
				gitRun(t, dir, "init", "-b", "main")
				gitRun(t, dir, "config", "user.email", "test@test.com")
				gitRun(t, dir, "config", "user.name", "test")
				trackSibling(t, dir, base)
				writeFile(t, filepath.Join(dir, siblingFile), churn)

				script := restoreSiblingScript(gitC, didMid)
				var wrapped string
				if gitC != "" {
					wrapped = "o=" + shellQuote(dir) + "\n" + script
				} else {
					wrapped = "cd " + shellQuote(dir) + "\n" + script
				}
				cmd := exec.Command("bash", "-c", wrapped)
				var combined strings.Builder
				cmd.Stdout = &combined
				cmd.Stderr = &combined
				_ = cmd.Run()
				if b, _ := os.ReadFile(filepath.Join(dir, siblingFile)); string(b) != base {
					t.Errorf("churn not restored via shell, got %q", string(b))
				}
				if !strings.Contains(combined.String(), "restored: predicate true") {
					t.Errorf("churn shell missing success provenance, out %q script %q", combined.String(), wrapped)
				}
				if gitC != "" {
					if !strings.Contains(combined.String(), "OV did") {
						t.Errorf("overlay churn missing OV did provenance, out %q", combined.String())
					}
				} else if strings.Contains(combined.String(), "OV did") || strings.Contains(combined.String(), "UK did") {
					t.Errorf("silent variant must not emit did provenance, out %q", combined.String())
				}
			})

			// Real edit → untouched + predicate false.
			t.Run("realEdit", func(t *testing.T) {
				dir := t.TempDir()
				gitRun(t, dir, "init", "-b", "main")
				gitRun(t, dir, "config", "user.email", "test@test.com")
				gitRun(t, dir, "config", "user.name", "test")
				trackSibling(t, dir, base)
				writeFile(t, filepath.Join(dir, siblingFile), realEdit)

				script := restoreSiblingScript(gitC, didMid)
				var wrapped string
				if gitC != "" {
					wrapped = "o=" + shellQuote(dir) + "\n" + script
				} else {
					wrapped = "cd " + shellQuote(dir) + "\n" + script
				}
				cmd := exec.Command("bash", "-c", wrapped)
				var combined strings.Builder
				cmd.Stdout = &combined
				cmd.Stderr = &combined
				_ = cmd.Run()
				if b, _ := os.ReadFile(filepath.Join(dir, siblingFile)); string(b) != realEdit {
					t.Errorf("real edit should stay untouched, got %q", string(b))
				}
				if !strings.Contains(combined.String(), "predicate false") {
					t.Errorf("real edit shell missing predicate false, out %q", combined.String())
				}
				if strings.Contains(combined.String(), "OV did") || strings.Contains(combined.String(), "UK did") {
					t.Errorf("real edit must not emit did provenance, out %q", combined.String())
				}
			})

			// Symlinked → never restored + verification failed (DCF-FR-007).
			t.Run("symlink", func(t *testing.T) {
				dir := t.TempDir()
				gitRun(t, dir, "init", "-b", "main")
				gitRun(t, dir, "config", "user.email", "test@test.com")
				gitRun(t, dir, "config", "user.name", "test")
				trackSibling(t, dir, base)
				sibPath := filepath.Join(dir, siblingFile)
				outside := filepath.Join(t.TempDir(), "outside.yaml")
				if err := os.WriteFile(outside, []byte("evil\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(sibPath); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, sibPath); err != nil {
					t.Fatal(err)
				}

				script := restoreSiblingScript(gitC, didMid)
				var wrapped string
				if gitC != "" {
					wrapped = "o=" + shellQuote(dir) + "\n" + script
				} else {
					wrapped = "cd " + shellQuote(dir) + "\n" + script
				}
				cmd := exec.Command("bash", "-c", wrapped)
				var combined strings.Builder
				cmd.Stdout = &combined
				cmd.Stderr = &combined
				_ = cmd.Run()
				if fi, err := os.Lstat(sibPath); err != nil || fi.Mode()&os.ModeSymlink == 0 {
					t.Fatalf("symlink should remain, fi %v err %v", fi, err)
				}
				if !strings.Contains(combined.String(), "verification failed") {
					t.Errorf("symlink shell missing verification failed, out %q", combined.String())
				}
				if strings.Contains(combined.String(), "restored: predicate true") {
					t.Errorf("symlink should not be restored, out %q", combined.String())
				}
			})
		})
	}

	// Upkeep did provenance: UK did is emitted exactly when a restore ran.
	t.Run("upkeepDidChurn", func(t *testing.T) {
		dir := t.TempDir()
		gitRun(t, dir, "init", "-b", "main")
		gitRun(t, dir, "config", "user.email", "test@test.com")
		gitRun(t, dir, "config", "user.name", "test")
		trackSibling(t, dir, base)
		writeFile(t, filepath.Join(dir, siblingFile), churn)
		wrapped := "cd " + shellQuote(dir) + "\n" + restoreSiblingScript("", siblingDidUpkeep)
		cmd := exec.Command("bash", "-c", wrapped)
		var combined strings.Builder
		cmd.Stdout = &combined
		cmd.Stderr = &combined
		_ = cmd.Run()
		if b, _ := os.ReadFile(filepath.Join(dir, siblingFile)); string(b) != base {
			t.Errorf("churn not restored via shell, got %q", string(b))
		}
		if !strings.Contains(combined.String(), "UK did restore sibling churn") {
			t.Errorf("upkeep churn missing UK did provenance, out %q", combined.String())
		}
	})

	t.Run("upkeepDidRealEdit", func(t *testing.T) {
		dir := t.TempDir()
		gitRun(t, dir, "init", "-b", "main")
		gitRun(t, dir, "config", "user.email", "test@test.com")
		gitRun(t, dir, "config", "user.name", "test")
		trackSibling(t, dir, base)
		writeFile(t, filepath.Join(dir, siblingFile), realEdit)
		wrapped := "cd " + shellQuote(dir) + "\n" + restoreSiblingScript("", siblingDidUpkeep)
		cmd := exec.Command("bash", "-c", wrapped)
		var combined strings.Builder
		cmd.Stdout = &combined
		cmd.Stderr = &combined
		_ = cmd.Run()
		if b, _ := os.ReadFile(filepath.Join(dir, siblingFile)); string(b) != realEdit {
			t.Errorf("real edit should stay untouched, got %q", string(b))
		}
		if strings.Contains(combined.String(), "UK did") {
			t.Errorf("real edit must not emit UK did, out %q", combined.String())
		}
	})
}

// TestSiblingDiffNotInterpolated verifies shell scripts never interpolate diff content.
func TestSiblingDiffNotInterpolated(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	cases := []struct {
		name   string
		script string
	}{
		{"inspect", inspectScript("/tmp/checkout", "", time.Time{})},
		{"overlaySync", overlaySyncScript("/tmp/checkout")},
		{"upkeep", upkeepScript("/tmp/checkout", true)},
		{"overlays", overlaysScript("/tmp/ghws", nil, true, "")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.script
			if strings.Contains(s, "eval ") {
				t.Errorf("%s contains eval, violates DCF-FR-008", tc.name)
			}
			if !strings.Contains(s, siblingFile) {
				t.Errorf("%s missing siblingFile fixed path", tc.name)
			}
			// Ensure diff content is handled as data file, not interpolated: the awk input is "$tmpdiff" as file arg.
			if strings.Contains(s, "!system(diff") || strings.Contains(s, "$diff_content") {
				t.Errorf("%s interpolates diff content", tc.name)
			}
		})
	}
	// Recorded diff fixture exercised via Go predicate: ensure untrusted diff with injection is not churn.
	head := siblingBaseContent()
	maliciousDiff := "diff --git a/.uf/sibling-repos.yaml b/.uf/sibling-repos.yaml\n" +
		"--- a/.uf/sibling-repos.yaml\n" +
		"+++ b/.uf/sibling-repos.yaml\n" +
		"@@ -1,4 +1,6 @@\n" +
		" siblings:\n" +
		"   - name: example\n" +
		"     url: https://example.com\n" +
		"     local_paths:\n" +
		"       - \"$(rm -rf /)\"\n" +
		"       - `evil`\n"
	if siblingChurnFromDiff(maliciousDiff, head, true) {
		t.Fatalf("malicious diff should not be considered churn")
	}
	// Shell parity: run awk predicate on same fixture.
	if got := runAwkPredicate(t, maliciousDiff, head, true); got != false {
		t.Fatalf("awk predicate should reject malicious diff")
	}
}

// TestPreflightRestoreFailureKeepsDirty verifies the fail-closed restoreFailed
// path: when the sibling restore's git checkout fails after the predicate
// passes, preflight keeps the checkout counted dirty (DCF-FR-002) and leaves
// a provenance record (DCF-FR-006).
func TestPreflightRestoreFailureKeepsDirty(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")
	churn := base + "      - /tmp/churn-one\n"
	sib := filepath.Join(work, siblingFile)
	writeFile(t, sib, churn)

	// Make the restore fail after the predicate passes: the sibling file and
	// its directory become read-only, so `git checkout HEAD --` cannot write.
	ufDir := filepath.Join(work, ".uf")
	if err := os.Chmod(ufDir, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sib, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(ufDir, 0o755)
		_ = os.Chmod(sib, 0o644)
	})

	d := newTestDispatcher(t, "refuse")
	// The preflight provenance prints are Go-side fmt.Fprintf(os.Stderr, ...)
	// calls; swap os.Stderr for a pipe to capture them. Subprocesses keep the
	// real fd 2, so only the Go-side prints land in the pipe.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	origStderr := os.Stderr
	os.Stderr = pw
	_, perr := d.preflight(context.Background(), d.localMachine(), work, TaskIssue, "acme/r#1")
	os.Stderr = origStderr
	pw.Close()
	captured, _ := io.ReadAll(pr)

	if perr == nil || !strings.Contains(perr.Error(), "dirty checkout") {
		t.Fatalf("restore failure must keep the checkout dirty, got %v", perr)
	}
	if b, _ := os.ReadFile(sib); string(b) != churn {
		t.Errorf("failed restore must leave churn untouched, got %q", string(b))
	}
	if !strings.Contains(string(captured), "sibling restore failed") || !strings.Contains(string(captured), ": restore:") {
		t.Errorf("missing restore-failure provenance, stderr %q", string(captured))
	}
}

// TestRefuseDirtySiblingChurn pins the refuseDirty call site: churn-only
// sibling edits pass, real sibling edits refuse (the second Go-side dirty
// gate), mirroring TestUntrackedLearningsAreNotDirty.
func TestRefuseDirtySiblingChurn(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")
	churn := base + "      - /tmp/churn-one\n"
	realEdit := "siblings:\n  - name: example\n    url: https://changed.example.com\n    local_paths:\n      - /tmp/base\n"
	d := newTestDispatcher(t, "refuse")
	ctx := context.Background()

	writeFile(t, filepath.Join(work, siblingFile), churn)
	if err := d.refuseDirty(ctx, d.localMachine(), work); err != nil {
		t.Fatalf("refuseDirty with sibling churn: %v", err)
	}

	writeFile(t, filepath.Join(work, siblingFile), realEdit)
	if err := d.refuseDirty(ctx, d.localMachine(), work); err == nil || !strings.Contains(err.Error(), "1 uncommitted") {
		t.Fatalf("refuseDirty with real sibling edit = %v, want dirty refusal", err)
	}
}

// TestWorkspacesSiblingChurnIsReady pins the parseWorkspaces call site: the
// Go-side filter is the only sibling handling on the health surface, so a
// churn-carrying workspace reports ready and a real sibling edit counts.
func TestWorkspacesSiblingChurnIsReady(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")
	churn := base + "      - /tmp/churn-one\n"
	realEdit := "siblings:\n  - name: example\n    url: https://changed.example.com\n    local_paths:\n      - /tmp/base\n"
	d := newTestDispatcher(t, "refuse")

	writeFile(t, filepath.Join(work, siblingFile), churn)
	if h := checkWorkspace(t, d, work); !h.Ready() || len(h.Dirty) != 0 {
		t.Errorf("churn-carrying workspace = %+v (problem %q), want ready", h, h.Problem())
	}

	writeFile(t, filepath.Join(work, siblingFile), realEdit)
	if h := checkWorkspace(t, d, work); h.Problem() != "1 uncommitted" {
		t.Errorf("real sibling edit problem = %q, want 1 uncommitted", h.Problem())
	}
}

// TestUpkeepRestoresSiblingChurn pins the upkeepScript sibling block through
// the dispatcher's execution path: churn is restored and recorded as done,
// real edits are left as work (exact Did/Left per TestUpkeepDivergedAndCache).
func TestUpkeepRestoresSiblingChurn(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	base := siblingBaseContent()
	churn := base + "      - /tmp/churn-one\n"
	realEdit := "siblings:\n  - name: example\n    url: https://changed.example.com\n    local_paths:\n      - /tmp/base\n"

	// Diverged main with churn-only sibling edit: restored, left diverged.
	d, upstream, work := upkeepTest(t, config.UpkeepAuto)
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")
	writeFile(t, filepath.Join(upstream, "c.txt"), "three\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "c4")
	writeFile(t, filepath.Join(work, "mine.txt"), "mine\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-q", "-m", "local commit on main")
	sib := filepath.Join(work, siblingFile)
	writeFile(t, sib, churn)
	head := gitRun(t, work, "rev-parse", "HEAD")

	u, err := d.upkeepCheckout(context.Background(), d.localMachine(), work)
	if err != nil {
		t.Fatal(err)
	}
	if gitRun(t, work, "rev-parse", "HEAD") != head {
		t.Error("a diverged main moved")
	}
	if !slices.Equal(u.Left, []string{"main diverged (+1 -1)", "no fork to back up to: no origin remote"}) || !slices.Equal(u.Did, []string{"restore sibling churn"}) {
		t.Errorf("upkeep = %+v", u)
	}
	if b, _ := os.ReadFile(sib); string(b) != base {
		t.Errorf("sibling churn not restored: %q", b)
	}

	// Diverged main with a real sibling edit: kept as work, no restore recorded.
	d2, upstream2, work2 := upkeepTest(t, config.UpkeepAuto)
	trackSibling(t, upstream2, base)
	gitRun(t, work2, "pull", "-q", "--ff-only")
	writeFile(t, filepath.Join(upstream2, "c.txt"), "three\n")
	gitRun(t, upstream2, "add", ".")
	gitRun(t, upstream2, "commit", "-q", "-m", "c4")
	writeFile(t, filepath.Join(work2, "mine.txt"), "mine\n")
	gitRun(t, work2, "add", ".")
	gitRun(t, work2, "commit", "-q", "-m", "local commit on main")
	sib2 := filepath.Join(work2, siblingFile)
	writeFile(t, sib2, realEdit)
	head2 := gitRun(t, work2, "rev-parse", "HEAD")

	u2, err := d2.upkeepCheckout(context.Background(), d2.localMachine(), work2)
	if err != nil {
		t.Fatal(err)
	}
	if gitRun(t, work2, "rev-parse", "HEAD") != head2 {
		t.Error("a diverged main moved")
	}
	if !slices.Contains(u2.Left, "main diverged (+1 -1)") {
		t.Errorf("left = %q", u2.Left)
	}
	if slices.Contains(u2.Did, "restore sibling churn") {
		t.Errorf("real edit must not be recorded as restored, did = %q", u2.Did)
	}
	if b, _ := os.ReadFile(sib2); string(b) != realEdit {
		t.Errorf("real sibling edit must be kept, got %q", b)
	}

	// Churn-only on an otherwise clean checkout: restored, then fast-forwarded.
	d3, upstream3, work3 := upkeepTest(t, config.UpkeepAuto)
	trackSibling(t, upstream3, base)
	gitRun(t, work3, "pull", "-q", "--ff-only")
	writeFile(t, filepath.Join(upstream3, "c.txt"), "three\n")
	gitRun(t, upstream3, "add", ".")
	gitRun(t, upstream3, "commit", "-q", "-m", "c4")
	sib3 := filepath.Join(work3, siblingFile)
	writeFile(t, sib3, churn)
	head3 := gitRun(t, work3, "rev-parse", "HEAD")

	u3, err := d3.upkeepCheckout(context.Background(), d3.localMachine(), work3)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(sib3); string(b) != base {
		t.Errorf("sibling churn not restored: %q", b)
	}
	if !slices.Equal(u3.Did, []string{"restore sibling churn", "fast-forward main by 1"}) {
		t.Errorf("did = %q", u3.Did)
	}
	if gitRun(t, work3, "rev-parse", "HEAD") == head3 || !fileExists(filepath.Join(work3, "c.txt")) {
		t.Errorf("checkout not fast-forwarded after restore, did = %q", u3.Did)
	}
}
