package main

import (
	"bytes"
	"strings"
	"testing"
)

// gh-hud supervisor: the usage floor. The two exits this command ships
// are the only acts it runs; anything else — including the pause,
// resume and windows acts later tasks add — is the usage, exit 2, until
// they land. The checks run before the dial, so no hub needs to answer.
func TestRunSupervisorUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := runSupervisor(nil, &out, &errb); code != 2 || !strings.Contains(errb.String(), "gh-hud supervisor approve") {
		t.Errorf("no acts: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"pause"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "gh-hud supervisor object") {
		t.Errorf("an act that hasn't landed: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"approve"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "want one window id") {
		t.Errorf("approve without an id: code %d, stderr %s", code, errb.String())
	}
}
