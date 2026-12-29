package dispatch

// The epic issue's labels are stored on the epic by the status check that
// reads its hold label ([epics.labels] routing reads them): confirmed once
// a check reads the issue, carried on every check, kept in epics.json, and
// unknown — not empty — while no check has read it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jflowers/gh-hud/internal/epic"
)

func TestEpicLabelsFromRefresh(t *testing.T) {
	d, g, _ := epicSetup(t, planJSON(planAnswer))
	ref, _ := d.EnrollEpic("acme/app#100")
	// The read plans the epic; it confirms no labels — only a status
	// check does, the one that fills Held.
	read(t, d, ref)
	if e := d.Epics()[0]; e.LabelsKnown || e.Labels != nil {
		t.Fatalf("before a check: labels = %v, known = %v", e.Labels, e.LabelsKnown)
	}

	g.labels = []string{"epic", "lean-build"}
	d.checkEpics()
	e := d.Epics()[0]
	if !e.LabelsKnown || !slices.Equal(e.Labels, []string{"epic", "lean-build"}) {
		t.Errorf("labels = %v, known = %v, want the epic issue's labels", e.Labels, e.LabelsKnown)
	}

	// A label changed on GitHub: the next check carries the new set.
	g.labels = []string{"epic", "fullsend-build"}
	d.checkEpics()
	if e = d.Epics()[0]; !e.LabelsKnown || !slices.Equal(e.Labels, []string{"epic", "fullsend-build"}) {
		t.Errorf("labels after a change = %v, known = %v", e.Labels, e.LabelsKnown)
	}

	// The stored epics keep them: the snapshot a restarted hub loads.
	data, err := os.ReadFile(filepath.Join(d.o().StateDir, epicsName))
	if err != nil {
		t.Fatal(err)
	}
	var saved []epic.Epic
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || !saved[0].LabelsKnown || !slices.Equal(saved[0].Labels, []string{"epic", "fullsend-build"}) {
		t.Errorf("saved epic = %+v, want its confirmed labels", saved)
	}
}

// A status check that can't read the epic issue confirms nothing: an epic
// it never read keeps LabelsKnown false (not the same as unlabelled), and
// one an earlier check confirmed keeps the last confirmed set, like Held.
func TestEpicLabelsMissingFetch(t *testing.T) {
	d, g, _ := epicSetup(t, planJSON(planAnswer))
	ref, _ := d.EnrollEpic("acme/app#100")
	read(t, d, ref)

	g.fail = true
	d.checkEpics()
	if e := d.Epics()[0]; e.LabelsKnown || e.Labels != nil {
		t.Errorf("labels = %v, known = %v, want unknown without a read", e.Labels, e.LabelsKnown)
	}

	// A later check that does read the issue confirms its labels.
	g.fail, g.labels = false, []string{"epic"}
	d.checkEpics()
	if e := d.Epics()[0]; !e.LabelsKnown || !slices.Equal(e.Labels, []string{"epic"}) {
		t.Errorf("labels = %v, known = %v, want the read set", e.Labels, e.LabelsKnown)
	}

	// And a check that fails after that keeps the confirmed set.
	g.fail = true
	d.checkEpics()
	if e := d.Epics()[0]; !e.LabelsKnown || !slices.Equal(e.Labels, []string{"epic"}) {
		t.Errorf("labels after a failed check = %v, known = %v, want the last confirmed set", e.Labels, e.LabelsKnown)
	}
}
