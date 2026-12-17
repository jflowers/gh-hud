package dispatch

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
	if perr != nil {
		t.Fatalf("preflight with sibling churn should pass: %v", perr)
	}
	// Success path must record the restore and nothing else (DCF-FR-006).
	if !strings.Contains(string(captured), "restored: predicate true") {
		t.Errorf("missing restore success provenance, stderr %q", string(captured))
	}
	for _, absent := range []string{"verification failed", "re-verification failed", "sibling restore failed", "status refresh failed", "predicate false"} {
		if strings.Contains(string(captured), absent) {
			t.Errorf("success path must not emit %q, stderr %q", absent, string(captured))
		}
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
				// Success path must carry no failure record (DCF-FR-006
				// presence/absence pairs).
				for _, absent := range []string{"verification failed", "re-verification failed", "checkout failed", "unobtainable diff", "predicate false"} {
					if strings.Contains(combined.String(), absent) {
						t.Errorf("churn success must not emit %q, out %q", absent, combined.String())
					}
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

// writeGitShim writes a PATH-fronted git wrapper used to force the
// sibling-restore arms that no real git state transition can reach.
// swapCheckout (when non-empty) is shell that replaces the
// `git checkout HEAD -- <siblingFile>` invocation instead of running it —
// standing in for the adversarial substitution between predicate and
// restore that DCF-FR-007's re-verification exists to catch. A real
// checkout can never produce it through a passing predicate: checking out
// a symlink (mode 120000) requires a typechange in HEAD, and a typechange
// diff always carries removed lines, failing the predicate first. When
// failStatusN is positive, the Nth `status --porcelain
// --untracked-files=all` invocation exits 1, forcing the preflight's
// post-restore status-refresh failure (DCF-FR-002). Every other
// invocation delegates to the real git.
func writeGitShim(t *testing.T, swapCheckout string, failStatusN int) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("lookpath git: %v", err)
	}
	checkoutBranch := ""
	if swapCheckout != "" {
		checkoutBranch = "if [ \"$1\" = \"checkout\" ] && [ \"$2\" = \"HEAD\" ] && [ \"$3\" = \"--\" ] && [ \"$4\" = \"" + siblingFile + "\" ]; then\n" +
			swapCheckout + "\nexit 0\nfi\n"
	}
	script := "#!/bin/sh\n" +
		"REAL=" + shellQuote(realGit) + "\n" +
		"C=\"$(dirname \"$0\")/count\"\n" +
		"if [ \"$1\" = \"status\" ] && [ \"$2\" = \"--porcelain\" ] && [ \"$3\" = \"--untracked-files=all\" ]; then\n" +
		"n=$(cat \"$C\" 2>/dev/null || echo 0); n=$((n + 1)); echo \"$n\" > \"$C\"\n" +
		"if [ \"$n\" -eq " + strconv.Itoa(failStatusN) + " ]; then echo \"git-shim: status unavailable\" >&2; exit 1; fi\n" +
		"fi\n" +
		checkoutBranch +
		"exec \"$REAL\" \"$@\"\n"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// runRestoreScript executes the silent restoreSiblingScript variant in dir
// via bash and returns the combined stdout+stderr, so failure-arm tests can
// assert provenance records (DCF-FR-006).
func runRestoreScript(t *testing.T, dir string) string {
	t.Helper()
	wrapped := "cd " + shellQuote(dir) + "\n" + restoreSiblingScript("", "")
	var combined strings.Builder
	cmd := exec.Command("bash", "-c", wrapped)
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	_ = cmd.Run()
	return combined.String()
}

// assertRestoreRecords asserts each want record is present and each absent
// record is missing from captured restore output — presence/absence pairs,
// not string containment alone (DCF-FR-006).
func assertRestoreRecords(t *testing.T, out string, want, absent []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("missing provenance record %q, output:\n%s", w, out)
		}
	}
	for _, a := range absent {
		if strings.Contains(out, a) {
			t.Errorf("unexpected provenance record %q, output:\n%s", a, out)
		}
	}
}

// TestSiblingRestoreShellFailureArms forces every failure arm of the
// sibling restore shell script to fire and asserts each arm's exact
// provenance record plus absence of unrelated records (DCF-FR-006:
// "Tests MUST assert the record in every path, for success and failure
// alike"). The arms past the predicate — checkout materializing a file
// that fails re-verification — cannot be produced by any real git state
// transition, so they are forced with a PATH-fronted git shim performing
// the substitution at the checkout step.
func TestSiblingRestoreShellFailureArms(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	base := siblingBaseContent()
	churn := base + "      - /tmp/churn-one\n"
	sib := func(dir string) string { return filepath.Join(dir, siblingFile) }
	initRepo := func(t *testing.T) string {
		dir := t.TempDir()
		gitRun(t, dir, "init", "-q", "-b", "main")
		return dir
	}

	t.Run("verification realpath", func(t *testing.T) {
		dir := initRepo(t)
		trackSibling(t, dir, base)
		if err := os.Remove(sib(dir)); err != nil {
			t.Fatal(err)
		}
		out := runRestoreScript(t, dir)
		assertRestoreRecords(t, out,
			[]string{"sibling restore verification failed: .: verification: realpath"},
			[]string{"restored: predicate true", "sibling restore: .: predicate false", "re-verification", "unobtainable diff", "checkout failed"})
		if _, err := os.Lstat(sib(dir)); !os.IsNotExist(err) {
			t.Errorf("deleted file must stay deleted, stat err %v", err)
		}
	})

	t.Run("verification outside root", func(t *testing.T) {
		dir := initRepo(t)
		trackSibling(t, dir, base)
		outside := filepath.Join(t.TempDir(), "outside.yaml")
		if err := os.WriteFile(outside, []byte("evil\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(sib(dir)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, sib(dir)); err != nil {
			t.Fatal(err)
		}
		out := runRestoreScript(t, dir)
		assertRestoreRecords(t, out,
			[]string{"sibling restore verification failed: .: verification: outside root"},
			[]string{"restored: predicate true", "sibling restore verification failed: .: verification: realpath", "sibling restore verification failed: .: verification: not regular", "sibling restore verification failed: .: verification: contains ..", "re-verification", "checkout failed"})
		if fi, err := os.Lstat(sib(dir)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("symlink must remain, fi %v err %v", fi, err)
		}
	})

	t.Run("verification not regular", func(t *testing.T) {
		dir := initRepo(t)
		trackSibling(t, dir, base)
		if err := os.Remove(sib(dir)); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(sib(dir), 0o755); err != nil {
			t.Fatal(err)
		}
		out := runRestoreScript(t, dir)
		assertRestoreRecords(t, out,
			[]string{"sibling restore verification failed: .: verification: not regular"},
			[]string{"restored: predicate true", "sibling restore verification failed: .: verification: outside root", "sibling restore verification failed: .: verification: realpath", "sibling restore verification failed: .: verification: contains ..", "re-verification", "checkout failed"})
		if fi, err := os.Lstat(sib(dir)); err != nil || !fi.IsDir() {
			t.Errorf("directory must remain, fi %v err %v", fi, err)
		}
	})

	t.Run("verification contains ..", func(t *testing.T) {
		// A ".." inside a path component is what the case-arm matches;
		// canonicalization never leaves ".." as a segment, so the arm
		// fires on component names like this one.
		dir := filepath.Join(t.TempDir(), "base..dir")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		gitRun(t, dir, "init", "-q", "-b", "main")
		trackSibling(t, dir, base)
		writeFile(t, sib(dir), churn)
		out := runRestoreScript(t, dir)
		assertRestoreRecords(t, out,
			[]string{"sibling restore verification failed: .: verification: contains .."},
			[]string{"restored: predicate true", "sibling restore verification failed: .: verification: outside root", "sibling restore verification failed: .: verification: not regular", "sibling restore verification failed: .: verification: realpath", "re-verification", "checkout failed"})
		if b, _ := os.ReadFile(sib(dir)); string(b) != churn {
			t.Errorf("fail-closed verification must leave churn untouched, got %q", b)
		}
	})

	t.Run("predicate unobtainable diff", func(t *testing.T) {
		dir := t.TempDir() // deliberately not a git repository
		if err := os.MkdirAll(filepath.Dir(sib(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, sib(dir), churn)
		out := runRestoreScript(t, dir)
		assertRestoreRecords(t, out,
			[]string{"sibling restore failed: .: predicate: unobtainable diff", "sibling restore: .: predicate false: unobtainable diff"},
			[]string{"restored: predicate true", "sibling restore verification failed", "checkout failed", "re-verification"})
	})

	t.Run("restore checkout failed", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("permission-based fixture is unreliable as root")
		}
		dir := initRepo(t)
		trackSibling(t, dir, base)
		writeFile(t, sib(dir), churn)
		ufDir := filepath.Join(dir, ".uf")
		if err := os.Chmod(ufDir, 0o500); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(sib(dir), 0o400); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = os.Chmod(ufDir, 0o755)
			_ = os.Chmod(sib(dir), 0o644)
		})
		out := runRestoreScript(t, dir)
		assertRestoreRecords(t, out,
			[]string{"sibling restore failed: .: restore: checkout failed"},
			[]string{"restored: predicate true", "sibling restore: .: predicate false", "re-verification", "unobtainable"})
		if b, _ := os.ReadFile(sib(dir)); string(b) != churn {
			t.Errorf("failed restore must leave churn untouched, got %q", b)
		}
	})

	// The re-verification arms: the shim substitutes the checked-out file
	// at the checkout step, so the script's re-verification runs against
	// each swapped state exactly as it would after a real substitution.
	// The realpath arm's empty orig2 also trips the outside-root and
	// not-regular checks (each records independently); those cascade
	// records are deliberately left unasserted.
	swapArm := func(t *testing.T, swap string, want, absent []string, wantTarget string) {
		dir := initRepo(t)
		trackSibling(t, dir, base)
		writeFile(t, sib(dir), churn)
		shimDir := writeGitShim(t, swap, 0)
		t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
		out := runRestoreScript(t, dir)
		assertRestoreRecords(t, out, append([]string{"sibling restore: .: restored: predicate true"}, want...), absent)
		fi, err := os.Lstat(sib(dir))
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("checkout must leave the substituted symlink, fi %v err %v", fi, err)
		}
		if got, _ := os.Readlink(sib(dir)); got != wantTarget {
			t.Errorf("substituted symlink target = %q want %q", got, wantTarget)
		}
	}

	t.Run("re-verification realpath", func(t *testing.T) {
		swapArm(t,
			"rm -f "+siblingFile+"; ln -s /nonexistent-shim-target "+siblingFile,
			[]string{"sibling restore re-verification failed: .: re-verification: realpath"},
			[]string{"sibling restore verification failed", "sibling restore failed: .: restore: checkout failed"},
			"/nonexistent-shim-target")
	})

	t.Run("re-verification outside root", func(t *testing.T) {
		outside := filepath.Join(t.TempDir(), "outside.yaml")
		if err := os.WriteFile(outside, []byte("evil\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		swapArm(t,
			"rm -f "+siblingFile+"; ln -s "+shellQuote(outside)+" "+siblingFile,
			[]string{"sibling restore re-verification failed: .: re-verification: outside root"},
			[]string{"sibling restore re-verification failed: .: re-verification: realpath", "sibling restore re-verification failed: .: re-verification: not regular", "sibling restore re-verification failed: .: re-verification: contains .."},
			outside)
	})

	t.Run("re-verification not regular", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "outside-dir")
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		swapArm(t,
			"rm -f "+siblingFile+"; ln -s "+shellQuote(target)+" "+siblingFile,
			[]string{"sibling restore re-verification failed: .: re-verification: outside root", "sibling restore re-verification failed: .: re-verification: not regular"},
			[]string{"sibling restore re-verification failed: .: re-verification: realpath", "sibling restore re-verification failed: .: re-verification: contains .."},
			target)
	})

	// The subtest name must not contain "..": t.TempDir() embeds the test
	// name in the repo path, and a ".." there would fire the initial
	// verification arm before the checkout ever runs. The esc..ape target
	// supplies the dots the re-verification case-arm must match.
	t.Run("re-verification contains dotdot", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "esc..ape", "outside")
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("evil\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		swapArm(t,
			"rm -f "+siblingFile+"; ln -s "+shellQuote(target)+" "+siblingFile,
			[]string{"sibling restore re-verification failed: .: re-verification: outside root", "sibling restore re-verification failed: .: re-verification: contains .."},
			[]string{"sibling restore re-verification failed: .: re-verification: realpath", "sibling restore re-verification failed: .: re-verification: not regular"},
			target)
	})
}

// TestPreflightRestoreReverifyFailureKeepsDirty forces the Go preflight's
// post-restore re-verification arm (DCF-FR-002 fail closed): a PATH-fronted
// git shim substitutes a symlink at the checkout step — the same
// substitution TestSiblingRestoreShellFailureArms forces shell-side — so
// the restore completes, re-verification fails, the failure is recorded
// (DCF-FR-006), and the checkout stays counted dirty.
func TestPreflightRestoreReverifyFailureKeepsDirty(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")
	writeFile(t, filepath.Join(work, siblingFile), base+"      - /tmp/churn-one\n")

	shimDir := writeGitShim(t, "rm -f "+siblingFile+"; ln -s /nonexistent-shim-target "+siblingFile, 0)
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	d := newTestDispatcher(t, "refuse")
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
		t.Fatalf("re-verification failure must keep the checkout dirty, got %v", perr)
	}
	if fi, err := os.Lstat(filepath.Join(work, siblingFile)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("substituted symlink must remain, fi %v err %v", fi, err)
	}
	out := string(captured)
	for _, want := range []string{"sibling restore re-verification failed", "re-verification: sibling file is symlink"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing re-verification provenance %q, stderr %q", want, out)
		}
	}
	for _, absent := range []string{"restored: predicate true", "status refresh failed", "sibling restore failed:", "sibling restore verification failed"} {
		if strings.Contains(out, absent) {
			t.Errorf("re-verification arm must not emit %q, stderr %q", absent, out)
		}
	}
}

// TestPreflightStatusRefreshFailureKeepsDirty forces the status-refresh
// failure flag (DCF-FR-002): the shim fails exactly the second
// `status --porcelain --untracked-files=all` — the post-restore refresh —
// so the restore stands, the pre-restore status stays authoritative (never
// trusted as clean), the sibling file counts as dirty, and the failure is
// recorded (DCF-FR-006).
func TestPreflightStatusRefreshFailureKeepsDirty(t *testing.T) {
	if testing.Short() {
		t.Skip("integration test spawns git/awk/bash subprocesses")
	}
	upstream, work := setupClone(t)
	base := siblingBaseContent()
	trackSibling(t, upstream, base)
	gitRun(t, work, "pull", "-q", "--ff-only")
	writeFile(t, filepath.Join(work, siblingFile), base+"      - /tmp/churn-one\n")

	shimDir := writeGitShim(t, "", 2)
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	d := newTestDispatcher(t, "refuse")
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
		t.Fatalf("refresh failure must keep the checkout dirty, got %v", perr)
	}
	if b, _ := os.ReadFile(filepath.Join(work, siblingFile)); string(b) != base {
		t.Errorf("restore must stand when only the refresh fails, got %q", b)
	}
	out := string(captured)
	for _, want := range []string{"restored: predicate true", "status refresh failed"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing status-refresh provenance %q, stderr %q", want, out)
		}
	}
	for _, absent := range []string{"re-verification failed", "sibling restore failed:", "sibling restore verification failed"} {
		if strings.Contains(out, absent) {
			t.Errorf("refresh arm must not emit %q, stderr %q", absent, out)
		}
	}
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
	for _, absent := range []string{"restored: predicate true", "status refresh failed", "re-verification failed", "predicate false"} {
		if strings.Contains(string(captured), absent) {
			t.Errorf("checkout-failure arm must not emit %q, stderr %q", absent, string(captured))
		}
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
