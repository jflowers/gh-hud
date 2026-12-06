package hub

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

// notices drains the events a pass emitted.
func notices(events <-chan Event) []string {
	var out []string
	for {
		select {
		case e := <-events:
			out = append(out, e.Text)
		case <-time.After(50 * time.Millisecond):
			return out
		}
	}
}

func TestRegisterMachinesSaysEachThingOnce(t *testing.T) {
	var added []string
	var failed map[string]error
	h := New(Options{
		Fetch:      func(context.Context) *model.FetchResult { return nil },
		Dispatcher: &fakeDisp{owner: true},
		RegisterMachines: func(context.Context, *config.Config) ([]string, map[string]error, error) {
			return added, failed, nil
		},
	})
	_, events := h.Subscribe(t.Context())
	ctx := t.Context()

	added, failed = []string{"mini2"}, map[string]error{"lap9": errors.New("ssh: no route")}
	h.registerMachines(ctx)
	got := notices(events)
	if len(got) != 2 || !strings.Contains(got[0], "saved mini2") || !strings.Contains(got[1], "couldn't save lap9") {
		t.Errorf("first pass %q", got)
	}
	added = nil
	h.registerMachines(ctx) // the same failure: not said again
	if got := notices(events); len(got) != 0 {
		t.Errorf("second pass %q, want nothing", got)
	}
}

// A hub that follows another gh-hud leaves herdr alone.
func TestRegisterMachinesOnlyWhenOwningDispatch(t *testing.T) {
	called := false
	h := New(Options{
		Fetch:      func(context.Context) *model.FetchResult { return nil },
		Dispatcher: &fakeDisp{owner: false},
		RegisterMachines: func(context.Context, *config.Config) ([]string, map[string]error, error) {
			called = true
			return nil, nil, nil
		},
	})
	h.registerMachines(t.Context())
	if called {
		t.Error("a follower registered machines")
	}
}
