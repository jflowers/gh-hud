package dispatch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// fakeNpm puts an npm on PATH that installs by writing npm's own marker,
// node_modules/.package-lock.json, or fails when fail is set.
func fakeNpm(t *testing.T, fail bool) {
	t.Helper()
	bin := t.TempDir()
	body := "#!/bin/sh\nmkdir -p node_modules && echo '{}' > node_modules/.package-lock.json\n"
	if fail {
		body = "#!/bin/sh\necho 'npm error 404 Not Found - @nope/plugin' >&2\nexit 1\n"
	}
	writeFile(t, filepath.Join(bin, "npm"), body)
	if err := os.Chmod(filepath.Join(bin, "npm"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func mkdirAll(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func runPlugins(t *testing.T, dir string, report bool) UpkeepResult {
	t.Helper()
	out, err := exec.Command("bash", "-c", pluginsScript(dir, report)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	u, _ := parseUpkeep(string(out))
	return u
}

func TestPluginsScript(t *testing.T) {
	fakeNpm(t, false)
	dir := t.TempDir()

	// No .opencode, or no package.json in it: nothing to do.
	if u := runPlugins(t, dir, false); u.String() != "up to date" {
		t.Errorf("no .opencode = %q", u)
	}
	oc := filepath.Join(dir, ".opencode")
	mkdirAll(t, oc)
	if u := runPlugins(t, dir, false); u.String() != "up to date" {
		t.Errorf("no package.json = %q", u)
	}

	// Never installed: report says it would, and installs nothing.
	writeFile(t, filepath.Join(oc, "package.json"), `{"dependencies":{"@opencode-ai/plugin":"1.19.0"}}`)
	if u := runPlugins(t, dir, true); !slices.Equal(u.Did, []string{"install opencode plugins"}) {
		t.Errorf("report = %+v", u)
	}
	mark := filepath.Join(oc, "node_modules", ".package-lock.json")
	if fileExists(mark) {
		t.Fatal("report mode installed")
	}

	// Installs, then is up to date.
	if u := runPlugins(t, dir, false); !slices.Equal(u.Did, []string{"install opencode plugins"}) {
		t.Errorf("install = %+v", u)
	}
	if !fileExists(mark) {
		t.Fatal("not installed")
	}
	if u := runPlugins(t, dir, false); u.String() != "up to date" {
		t.Errorf("installed = %q", u)
	}

	// package.json newer than the install: installs again.
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(filepath.Join(oc, "package.json"), later, later); err != nil {
		t.Fatal(err)
	}
	if u := runPlugins(t, dir, false); !slices.Equal(u.Did, []string{"install opencode plugins"}) {
		t.Errorf("stale install = %+v", u)
	}
}

func TestPluginsScriptFailure(t *testing.T) {
	fakeNpm(t, true)
	dir := t.TempDir()
	mkdirAll(t, filepath.Join(dir, ".opencode"))
	writeFile(t, filepath.Join(dir, ".opencode", "package.json"), `{}`)
	u := runPlugins(t, dir, false)
	want := []string{"opencode plugins: npm install failed: npm error 404 Not Found - @nope/plugin"}
	if len(u.Did) != 0 || !slices.Equal(u.Left, want) {
		t.Errorf("failed install = %+v", u)
	}
}

// Upkeep installs a checkout's plugins along with the fast-forward.
func TestUpkeepInstallsPlugins(t *testing.T) {
	fakeNpm(t, false)
	d, _, work := upkeepTest(t, config.UpkeepAuto)
	mkdirAll(t, filepath.Join(work, ".opencode"))
	writeFile(t, filepath.Join(work, ".opencode", "package.json"), `{}`)
	u, err := d.upkeepCheckout(context.Background(), d.localMachine(), work)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(u.Did, []string{"fast-forward main by 1", "install opencode plugins"}) {
		t.Errorf("upkeep = %+v", u)
	}
	if !fileExists(filepath.Join(work, ".opencode", "node_modules", ".package-lock.json")) {
		t.Error("plugins not installed")
	}
}
