package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// usageExport is an `opencode export` with one assistant message per
// entry of toks ({input, output, reasoning, cache read, cache write}),
// the bash commands cmds, and task calls into children (a "bg:" prefix
// marks a background one).
func usageExport(toks [][5]int64, cmds []string, children ...string) string {
	var msgs []string
	msgs = append(msgs, `{"info":{"role":"user"},"parts":[{"type":"text","text":"go"}]}`)
	for _, t := range toks {
		msgs = append(msgs, fmt.Sprintf(`{"info":{"role":"assistant","cost":0.5,"tokens":{"total":1,"input":%d,"output":%d,"reasoning":%d,"cache":{"read":%d,"write":%d}}},"parts":[{"type":"step-finish"}]}`, t[0], t[1], t[2], t[3], t[4]))
	}
	var parts []string
	for _, c := range cmds {
		parts = append(parts, fmt.Sprintf(`{"type":"tool","tool":"bash","state":{"status":"completed","input":{"command":%q}}}`, c))
	}
	for _, c := range children {
		id, bg := strings.CutPrefix(c, "bg:")
		parts = append(parts, fmt.Sprintf(`{"type":"tool","tool":"task","state":{"metadata":{"sessionId":%q,"background":%v}}}`, id, bg))
	}
	parts = append(parts, `{"type":"tool","tool":"read","state":{"input":{"filePath":"a.go"}}}`)
	msgs = append(msgs, `{"info":{"role":"assistant"},"parts":[`+strings.Join(parts, ",")+`]}`)
	return "login noise\n" + `{"info":{"id":"s"},"messages":[` + strings.Join(msgs, ",") + `]}`
}

func TestRipwireCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		"ripwire .": true,
		"ripwire . --for='how does dispatch work'":                                             true,
		"/home/u/.local/share/mise/installs/github-redhat-et-ripwire/0.7.2/ripwire . --defs=X": true,
		"cd internal && ripwire . --callers=Run":                                               true,
		"RIPWIRE_CACHE_DIR=/tmp ripwire . --impact=X":                                          true,
		"ripwire --legend-seen=/x/seen . --defs=X | head -50":                                  true,
		"echo $(ripwire . --dead-code)":                                                        true,
		"git log ripwire.go":                                                                   false,
		"grep -rn ripwire .":                                                                   false,
		"mise where github:redhat-et/ripwire":                                                  false,
		"ls ~/.ripwire":                                                                        false,
	} {
		if got := ripwireCommand.MatchString(cmd); got != want {
			t.Errorf("%q: ripwire call = %v, want %v", cmd, got, want)
		}
	}
}

// TestReadUsage sums the run's session and every subagent under it,
// background ones included, reads each session once, and marks the usage
// partial when a subagent can't be read.
func TestReadUsage(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	sessions := map[string]string{
		"c1": usageExport([][5]int64{{10, 1, 0, 100, 0}}, []string{"ripwire . --defs=X"}, "c3", "c2"),
		"c2": usageExport([][5]int64{{20, 2, 0, 200, 5}}, nil),
		"c3": usageExport([][5]int64{{30, 3, 1, 300, 0}}, []string{"go test ./..."}),
	}
	var read []string
	d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
		read = append(read, id)
		if out, ok := sessions[id]; ok {
			return out, nil
		}
		return "", errors.New("no session " + id)
	}
	root := usageExport([][5]int64{{100, 10, 5, 1000, 50}, {1, 1, 0, 0, 0}}, []string{"ripwire .", "git status"}, "c1", "bg:c2")
	u := d.readUsage(context.Background(), d.localMachine(), "/w", root)
	want := RunUsage{
		Input: 161, Output: 17, Reasoning: 6, CacheRead: 1600, CacheWrite: 55, Cost: 2.5,
		Steps: 9, ToolCalls: 12, RipwireCalls: 2, Sessions: 4,
	}
	if u == nil || *u != want {
		t.Fatalf("usage = %+v\nwant    %+v", u, want)
	}
	if got := strings.Join(read, ","); got != "c1,c2,c3" {
		t.Errorf("sessions read %s, want c1,c2,c3 once each", got)
	}
	if u.Total() != 161+17+6+1600+55 {
		t.Errorf("Total = %d", u.Total())
	}

	delete(sessions, "c3")
	if u := d.readUsage(context.Background(), d.localMachine(), "/w", root); u == nil || !u.Partial || u.Sessions != 3 {
		t.Fatalf("unreadable subagent: usage = %+v, want partial over 3 sessions", u)
	}
	if u := d.readUsage(context.Background(), d.localMachine(), "/w", "not json"); u != nil {
		t.Fatalf("unparsable root: usage = %+v, want nil", u)
	}
}

// TestReadUsageCap stops at maxUsageSessions and says the sums are low.
func TestReadUsageCap(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	n := 0
	d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
		n++
		return usageExport([][5]int64{{1, 0, 0, 0, 0}}, nil, id+"a", id+"b"), nil
	}
	u := d.readUsage(context.Background(), d.localMachine(), "/w", usageExport(nil, nil, "x"))
	if u == nil || !u.Partial || u.Sessions != maxUsageSessions || n != maxUsageSessions-1 {
		t.Fatalf("usage = %+v after %d exports; want partial at %d sessions", u, n, maxUsageSessions)
	}
}

// TestReadOutcomeUsage: a run's outcome carries its usage.
func TestReadOutcomeUsage(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return usageExport([][5]int64{{7, 3, 0, 0, 0}}, []string{"ripwire ."}), nil
	}
	o := d.readOutcome(context.Background(), d.localMachine(), "/w", "p")
	if o.usage == nil || o.usage.Input != 7 || o.usage.Output != 3 || o.usage.RipwireCalls != 1 {
		t.Fatalf("outcome usage = %+v", o.usage)
	}
}
