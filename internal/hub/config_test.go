package hub

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/model"
)

func reloadHub(t *testing.T, path string, d *fakeDisp) *Hub {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{
		Config:     cfg,
		ConfigPath: path,
		Fetch:      func(context.Context) *model.FetchResult { return nil },
		DispatchOptions: func(c *config.Config) dispatch.Options {
			return dispatch.Options{Agent: c.Agent, MaxConcurrent: c.MaxConcurrent, NoHubSlots: c.MaxConcurrent == 0}
		},
	}
	if d != nil {
		opts.Dispatcher = d
	}
	return New(opts)
}

func writeConfig(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestApplyConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfig(t, path, "max_concurrent = 2\n")
	d := &fakeDisp{owner: true, restart: []string{"dirs"}}
	h := reloadHub(t, path, d)

	next, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	next.MaxConcurrent = 3
	next.Supervisor.Enabled = true
	next.Hub.Listen = "127.0.0.1:9999"
	next.Runner = "local"
	changes, restart := h.ApplyConfig(next)

	if want := []string{"max_concurrent 2→3", "supervisor.enabled false→true"}; !slices.Equal(changes, want) {
		t.Errorf("changes %q, want %q", changes, want)
	}
	if want := []string{"runner", "hub.listen", "dirs"}; !slices.Equal(restart, want) {
		t.Errorf("restart %q, want %q", restart, want)
	}
	cur := h.Config()
	if cur.MaxConcurrent != 3 || !cur.Supervisor.Enabled {
		t.Errorf("live settings not applied: %+v", cur)
	}
	if cur.Hub.Listen != "127.0.0.1:0" || cur.Runner != "herdr" {
		t.Errorf("restart-only settings changed: listen %q runner %q", cur.Hub.Listen, cur.Runner)
	}
	if len(d.opts) != 1 || d.opts[0].MaxConcurrent != 3 {
		t.Errorf("dispatcher options %+v", d.opts)
	}
	if w := h.Snapshot().ConfigWarnings; len(w) != 1 || !strings.Contains(w[0], "restart the hub to apply runner, hub.listen, dirs") {
		t.Errorf("warnings %q", w)
	}
}

// A reload to max_concurrent = 0 rebuilds the dispatcher options with the
// hub's slots off, so the hub keeps taking no dispatch after a reload.
func TestApplyConfig_ReloadToZeroKeepsHubSlotsOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfig(t, path, "max_concurrent = 2\n")
	d := &fakeDisp{owner: true}
	h := reloadHub(t, path, d)

	next, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	next.MaxConcurrent = 0
	changes, restart := h.ApplyConfig(next)

	if want := []string{"max_concurrent 2→0"}; !slices.Equal(changes, want) {
		t.Errorf("changes %q, want %q", changes, want)
	}
	if len(restart) != 0 {
		t.Errorf("restart %q, want none", restart)
	}
	if len(d.opts) != 1 || d.opts[0].MaxConcurrent != 0 || !d.opts[0].NoHubSlots {
		t.Errorf("dispatcher options %+v, want zero slots with the flag", d.opts)
	}
	if got := h.Config().MaxConcurrent; got != 0 {
		t.Errorf("max_concurrent %d after apply, want 0", got)
	}
}

func TestCheckConfigReloads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfig(t, path, "max_concurrent = 2\n")
	h := reloadHub(t, path, nil)
	snaps, events := h.Subscribe(t.Context())
	<-snaps
	ctx := context.Background()

	h.checkConfig(ctx) // unchanged: nothing happens
	if got := h.Config().MaxConcurrent; got != 2 {
		t.Fatalf("max_concurrent %d", got)
	}

	writeConfig(t, path, "max_concurrent = 4\nrefresh_secs = 300\n")
	h.checkConfig(ctx)
	if got := h.Config().MaxConcurrent; got != 4 {
		t.Errorf("max_concurrent %d after reload, want 4", got)
	}
	if got := h.refreshEvery().Seconds(); got != 300 {
		t.Errorf("refresh every %vs, want 300", got)
	}
	if e := <-events; e.Text != "config reloaded: refresh_secs 120→300, max_concurrent 2→4" {
		t.Errorf("notice %q", e.Text)
	}

	// A broken file keeps the config and says so until it's fixed.
	writeConfig(t, path, "max_concurrent = [\n")
	h.checkConfig(ctx)
	if got := h.Config().MaxConcurrent; got != 4 {
		t.Errorf("a bad file changed the config: max_concurrent %d", got)
	}
	if w := h.Snapshot().ConfigWarnings; len(w) != 1 || !strings.HasPrefix(w[0], "config: reload failed, keeping the config loaded: ") {
		t.Errorf("warnings %q", w)
	}
	<-events

	writeConfig(t, path, "max_concurrent = 4\nrefresh_secs = 300\nnotify = false\n")
	h.checkConfig(ctx)
	if w := h.Snapshot().ConfigWarnings; len(w) != 0 {
		t.Errorf("warning kept after the fix: %q", w)
	}
	if e := <-events; e.Text != "config reloaded: notify true→false" {
		t.Errorf("notice after the fix %q", e.Text)
	}

	// The [dispatch] settings, decoded by hand, are named too.
	writeConfig(t, path, "max_concurrent = 4\nrefresh_secs = 300\nnotify = false\n\n[dispatch]\ndewey_reindex_timeout = \"4h\"\n")
	h.checkConfig(ctx)
	select {
	case e := <-events:
		if e.Text != "config reloaded: dispatch.dewey_reindex_timeout 2h0m0s→4h0m0s" {
			t.Errorf("notice for the reindex timeout %q", e.Text)
		}
	case <-time.After(5 * time.Second):
		t.Error("no notice for a dewey_reindex_timeout change")
	}

	// The lean cap reloads the same way.
	writeConfig(t, path, "max_concurrent = 4\nrefresh_secs = 300\nnotify = false\n\n[dispatch]\ndewey_reindex_timeout = \"4h\"\nlean_max_run = \"2h\"\n")
	h.checkConfig(ctx)
	select {
	case e := <-events:
		if e.Text != "config reloaded: dispatch.lean_max_run 4h0m0s→2h0m0s" {
			t.Errorf("notice for the lean cap %q", e.Text)
		}
	case <-time.After(5 * time.Second):
		t.Error("no notice for a lean_max_run change")
	}

	// A file that disappears keeps the config too.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	h.checkConfig(ctx)
	if w := h.Snapshot().ConfigWarnings; len(w) != 1 || !strings.Contains(w[0], "is gone") {
		t.Errorf("warnings %q", w)
	}
	if got := h.Config().MaxConcurrent; got != 4 {
		t.Errorf("a missing file changed the config: max_concurrent %d", got)
	}
}

// settableFleet is a fakeFleet that takes a reloaded machine list.
type settableFleet struct {
	fakeFleet
	got [][]string
	err error
}

func (f *settableFleet) SetMachines(ms []dispatch.Machine) error {
	if f.err != nil {
		return f.err
	}
	names := make([]string, 0, len(ms))
	for _, m := range ms {
		names = append(names, m.Name)
	}
	f.got = append(f.got, names)
	return nil
}

func fleetHub(t *testing.T, path string, f Fleet) *Hub {
	t.Helper()
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return New(Options{
		Config:     cfg,
		ConfigPath: path,
		Fetch:      func(context.Context) *model.FetchResult { return nil },
		Fleet:      f,
		FleetMachines: func(c *config.Config) []dispatch.Machine {
			out := make([]dispatch.Machine, 0, len(c.Fleet.Order))
			for _, name := range c.Fleet.Order {
				out = append(out, dispatch.Machine{Name: name})
			}
			return out
		},
	})
}

const twoMachines = "[[machines]]\nname = \"mini1\"\n\n[fleet]\nenabled = true\norder = [\"mini1\", \"local\"]\n"

// A machine added to [fleet] order joins the rollout with no restart.
func TestFleetOrderReloadsLive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfig(t, path, twoMachines)
	f := &settableFleet{}
	h := fleetHub(t, path, f)

	next, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	next.Machines = append(next.Machines, config.Machine{Name: "mini2"})
	next.Fleet.Order = []string{"mini2", "mini1", "hub"}
	changes, restart := h.ApplyConfig(next)
	if len(restart) != 0 {
		t.Errorf("restart %q, want none", restart)
	}
	if !slices.Contains(changes, "fleet.order changed") {
		t.Errorf("changes %q, want fleet.order", changes)
	}
	if len(f.got) != 1 || !slices.Equal(f.got[0], []string{"mini2", "mini1", "hub"}) {
		t.Errorf("fleet got %q", f.got)
	}
	if got := h.Config().Fleet.Order; !slices.Equal(got, []string{"mini2", "mini1", "hub"}) {
		t.Errorf("order in effect %q", got)
	}
}

// A fleet that can't take the order now keeps the old one, and says why.
func TestFleetOrderRefusedNeedsRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeConfig(t, path, twoMachines)
	f := &settableFleet{err: errors.New("fleet: mini1 is applying")}
	h := fleetHub(t, path, f)

	next, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	next.Fleet.Order = []string{"hub"}
	_, restart := h.ApplyConfig(next)
	if len(restart) != 1 || !strings.Contains(restart[0], "fleet.order") || !strings.Contains(restart[0], "mini1 is applying") {
		t.Errorf("restart %q, want fleet.order with the reason", restart)
	}
	if got := h.Config().Fleet.Order; !slices.Equal(got, []string{"mini1", "hub"}) {
		t.Errorf("order in effect %q, want the old one", got)
	}
}
