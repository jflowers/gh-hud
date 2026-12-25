package config

import (
	"reflect"
	"testing"
	"time"
)

func TestChanges(t *testing.T) {
	a := Default()
	if got := Changes(a, Default()); len(got) != 0 {
		t.Fatalf("no change gave %q", got)
	}
	b := Default()
	b.MaxConcurrent = a.MaxConcurrent + 1
	b.Supervisor.Enabled = !a.Supervisor.Enabled
	b.Orgs = append(b.Orgs, "acme")
	b.Agent = ""
	b.Warnings = []string{"not a setting"}
	want := []string{
		"orgs changed",
		"agent " + a.Agent + `→""`,
		"max_concurrent 2→3",
		"supervisor.enabled false→true",
	}
	if got := Changes(a, b); !reflect.DeepEqual(got, want) {
		t.Errorf("Changes = %q\nwant      %q", got, want)
	}

	// The [dispatch] scalars are decoded into untagged fields; they're
	// listed too, the durations as durations.
	c := Default()
	c.DeweyReindex = DeweyReindexAuto
	c.DeweyReindexTimeout = 4 * time.Hour
	c.LeanMaxRun = 2 * time.Hour
	want = []string{
		"dispatch.dewey_reindex report→auto",
		"dispatch.dewey_reindex_timeout 2h0m0s→4h0m0s",
		"dispatch.lean_max_run 4h0m0s→2h0m0s",
	}
	if got := Changes(a, c); !reflect.DeepEqual(got, want) {
		t.Errorf("Changes = %q\nwant      %q", got, want)
	}
}
