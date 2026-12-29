package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/model"
)

// lanHub serves b on a loopback LAN listener, as a hub on another machine
// would, and returns the flags that reach it. It takes the Backend the
// decisions tests' recording hubs also satisfy, not just the Fake.
func lanHub(t *testing.T, b hub.Backend) []string {
	t.Helper()
	flags, _ := lanHubInfo(t, b)
	return flags
}

// lanHubInfo is lanHub with ServeLAN's options, also returning what
// ServeLAN told.
func lanHubInfo(t *testing.T, b hub.Backend, opts ...api.LANOption) ([]string, api.LANInfo) {
	t.Helper()
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan api.LANInfo, 1)
	done := make(chan error, 1)
	go func() { done <- api.ServeLAN(ctx, "127.0.0.1:0", dir, b, func(i api.LANInfo) { ready <- i }, opts...) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Errorf("ServeLAN: %v", err)
		}
	})
	var info api.LANInfo
	select {
	case info = <-ready:
	case err := <-done:
		t.Fatalf("ServeLAN: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("ServeLAN never ready")
	}
	url := info.URLs[0]
	port := url[strings.LastIndex(url, ":"):]
	return []string{"-hub", "127.0.0.1" + port, "-token-file", info.TokenFile}, info
}

func ctl(t *testing.T, cmd string, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = runCtl(cmd, args, &o, &e)
	return code, o.String(), e.String()
}

func fakeHub() *hubtest.Fake {
	started := time.Date(2026, 11, 17, 9, 0, 0, 0, time.UTC)
	return &hubtest.Fake{
		Snap: hub.Snapshot{
			Dispatch: true,
			Usage: []dispatch.MachineUsage{{Name: "hub", Used: 1, Max: 3, OK: true, Role: dispatch.RoleAgents},
				{Name: "lap1", Max: 2, Role: dispatch.RoleAgents}, {Name: "lap2", Max: 4, Role: dispatch.RoleAgents, Off: true},
				{Name: "mini1", Role: dispatch.RoleServices}, {Name: "old", Max: 2}},
			Sessions: []dispatch.Session{
				{ID: "ses_1", Ref: "acme/app#7", Task: "issue", Machine: "lap2", Workspace: "app@oak", Running: true, State: "working"},
				{ID: "ses_0", Ref: "acme/app#6", Task: "ci"}, // finished: not an agent
			},
			Runs: []dispatch.Run{
				{ID: "r2", Ref: "acme/app#7", Task: "issue", Machine: "lap2", Workspace: "app@oak", Status: dispatch.RunRunning, StartedAt: started},
				{ID: "r1", Ref: "acme/app#5", Task: "review", Status: dispatch.RunFailed, Reason: "boom", StartedAt: started,
					Usage: &dispatch.RunUsage{Input: 175294, Output: 23498, Reasoning: 31322, CacheRead: 3872512, CacheWrite: 412,
						Cost: 12.5, Steps: 39, ToolCalls: 55, RipwireCalls: 3, Sessions: 4, Partial: true}},
			},
			Plan: []dispatch.PlanRow{
				{Item: model.Item{Repo: "acme/app", Num: 8, Title: "next one"}, Task: "issue", Stage: dispatch.Stage{Kind: dispatch.StageNext}, Epic: "acme/app#100"},
			},
			Queue: []dispatch.QueueEntry{{Ref: "acme/app#9", Task: "rebase", Title: "queued", LastErr: "no slot"}},
			Epics: []epic.Epic{{Ref: "acme/app#100", Title: "Epic", State: epic.StateApproved,
				Plan: &epic.Plan{ID: "p1", Nodes: []epic.Node{{Ref: "acme/app#8", State: epic.NodeReady}, {Ref: "acme/app#7", State: epic.NodeRunning}, {Ref: "acme/app#2", State: epic.NodeGated}}}}},
		},
		Item:   model.Item{Repo: "acme/app", Num: 8, Title: "next one", URL: "https://github.com/acme/app/issues/8", Kind: model.KindIssue},
		Menu:   []dispatch.MenuChoice{{Task: "issue", Cmd: "/uf.run-pipeline-plan #8", Target: "lap2:app@oak", Suggested: true}},
		Record: dispatch.Record{Task: "issue", Ref: "acme/app#8", Machine: "lap2", Workspace: "app@oak", PaneID: "p9"},
		Pos:    2,
		Pane:   "pane text\n",
		Talk:   hub.Transcript{Messages: []hub.TranscriptMessage{{Role: "assistant", Parts: []hub.TranscriptPart{{Text: "done"}, {Tool: "bash", Text: "go test", Failed: true}}}}},
	}
}

func TestStatusOverLAN(t *testing.T) {
	f := fakeHub()
	flags := lanHub(t, f)
	code, out, errOut := ctl(t, "status", flags...)
	if code != 0 {
		t.Fatalf("code %d: %s", code, errOut)
	}
	for _, want := range []string{"machines: hub 1/3  lap1 —  lap2 off  mini1 services  old —", "agents (1)", "acme/app#7", "lap2:app@oak", "plan (1)", "epic acme/app#100",
		"1. rebase acme/app#9  queued  (no slot)", "acme/app#100  [approved]  3 pieces, 0 done, 1 ready, 1 running, 1 need you"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	code, out, _ = ctl(t, "status", append(flags, "-json")...)
	var v statusView
	if code != 0 || json.Unmarshal([]byte(out), &v) != nil {
		t.Fatalf("status -json: %d %s", code, out)
	}
	if len(v.Agents) != 1 || v.Agents[0].Machine != "lap2" || len(v.Plan) != 1 || !v.Plan[0].Starts || v.Epics[0].NeedYou != 1 {
		t.Errorf("status -json = %+v", v)
	}
	// Each machine's role and dispatch state; an older hub sends no role.
	// A services box carries no ok: it runs no herdr, so it isn't down.
	want := []struct {
		role, dispatch, ok string
	}{
		{"agents", "on", "true"}, {"agents", "unreachable", "false"}, {"agents", "off", "false"}, {"services", "", ""}, {"agents", "unreachable", "false"},
	}
	if len(v.Machines) != len(want) {
		t.Fatalf("machines = %+v", v.Machines)
	}
	for i, w := range want {
		m := v.Machines[i]
		ok := ""
		if m.OK != nil {
			ok = fmt.Sprint(*m.OK)
		}
		if m.Role != w.role || m.Dispatch != w.dispatch || ok != w.ok {
			t.Errorf("%s: role %q dispatch %q ok %q, want %q %q %q", m.Name, m.Role, m.Dispatch, ok, w.role, w.dispatch, w.ok)
		}
	}
	var raw struct {
		Machines []map[string]any `json:"machines"`
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		t.Fatal(err)
	}
	if _, has := raw.Machines[3]["ok"]; has {
		t.Errorf("services box mini1 still has an ok field: %v", raw.Machines[3])
	}
}

func TestRunsFilter(t *testing.T) {
	flags := lanHub(t, fakeHub())
	_, out, _ := ctl(t, "runs", append(flags, "-ref", "https://github.com/acme/app/pull/5", "-json")...)
	var rs []runView
	if err := json.Unmarshal([]byte(out), &rs); err != nil || len(rs) != 1 || rs[0].ID != "r1" || rs[0].Machine != "hub" || rs[0].Reason != "boom" {
		t.Errorf("runs -ref = %s (%v)", out, err)
	}
	// The run's usage rides along into the JSON view.
	if len(rs) == 1 {
		want := dispatch.RunUsage{Input: 175294, Output: 23498, Reasoning: 31322, CacheRead: 3872512,
			CacheWrite: 412, Cost: 12.5, Steps: 39, ToolCalls: 55, RipwireCalls: 3, Sessions: 4, Partial: true}
		if rs[0].Usage == nil || *rs[0].Usage != want {
			t.Errorf("runs -ref usage = %+v, want %+v", rs[0].Usage, want)
		}
	}
	_, out, _ = ctl(t, "runs", append(flags, "-n", "1")...)
	if !strings.Contains(out, "r2") || strings.Contains(out, "r1") {
		t.Errorf("runs -n 1:\n%s", out)
	}
}

func TestDispatchPicksTheSuggestedTask(t *testing.T) {
	f := fakeHub()
	f.Expires = time.Date(2026, 12, 6, 15, 4, 0, 0, time.Local)
	flags := lanHub(t, f)
	// Flags after the ref parse too.
	code, out, errOut := ctl(t, "dispatch", append([]string{"acme/app#8"}, flags...)...)
	if code != 0 || out != "starting issue on acme/app#8; the hub keeps trying until 15:04\n" {
		t.Fatalf("dispatch: %d %q %s", code, out, errOut)
	}
	if f.Called("Start issue https://github.com/acme/app/issues/8") != 1 {
		t.Errorf("calls %v", f.Calls)
	}
	code, _, errOut = ctl(t, "dispatch", append([]string{"acme/app#8", "-task", "review"}, flags...)...)
	if code != 1 || !strings.Contains(errOut, "review can't run on acme/app#8 now (it can: issue)") {
		t.Errorf("dispatch -task review: %d %s", code, errOut)
	}
}

func TestDispatchSaysWhyNothingCanRun(t *testing.T) {
	f := fakeHub()
	f.Menu, f.Why = nil, "an agent is already running on it (lap2:app@oak)"
	flags := lanHub(t, f)
	code, _, errOut := ctl(t, "dispatch", append(flags, "acme/app#8")...)
	if code != 1 || !strings.Contains(errOut, "nothing can run on acme/app#8: an agent is already running") {
		t.Errorf("%d %s", code, errOut)
	}
	if f.Called("Start issue https://github.com/acme/app/issues/8") != 0 {
		t.Errorf("dispatched anyway: %v", f.Calls)
	}
}

func TestQueueAddAndRemove(t *testing.T) {
	f := fakeHub()
	flags := lanHub(t, f)
	if code, out, errOut := ctl(t, "queue", append([]string{"add", "acme/app#8"}, flags...)...); code != 0 || out != "issue on acme/app#8 queued at 2\n" {
		t.Errorf("queue add: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := ctl(t, "queue", append([]string{"rm", "acme/app#9"}, flags...)...); code != 2 || !strings.Contains(errOut, "rm needs -task") {
		t.Errorf("queue rm without -task: %d %s", code, errOut)
	}
	if code, _, errOut := ctl(t, "queue", append([]string{"rm", "https://github.com/acme/app/pull/9", "-task", "rebase"}, flags...)...); code != 0 {
		t.Errorf("queue rm: %d %s", code, errOut)
	}
	if f.Called("Unqueue rebase acme/app#9") != 1 {
		t.Errorf("calls %v", f.Calls)
	}
}

func TestTranscriptAndPaneByRef(t *testing.T) {
	f := fakeHub()
	flags := lanHub(t, f)
	code, out, errOut := ctl(t, "transcript", append([]string{"acme/app#7"}, flags...)...)
	if code != 0 || !strings.Contains(out, "run r2: issue on acme/app#7 (lap2:app@oak), running") || !strings.Contains(out, "✗ bash: go test") {
		t.Errorf("transcript: %d %s %s", code, out, errOut)
	}
	if code, out, _ := ctl(t, "pane", append([]string{"r1"}, flags...)...); code != 0 || out != "pane text\n" {
		t.Errorf("pane: %d %q", code, out)
	}
	if code, _, errOut := ctl(t, "pane", append([]string{"acme/app#99"}, flags...)...); code != 1 || !strings.Contains(errOut, "no run on acme/app#99") {
		t.Errorf("pane on an item with no run: %d %s", code, errOut)
	}
}

func TestWrongTokenFailsClearly(t *testing.T) {
	flags := lanHub(t, fakeHub())
	bad := filepath.Join(t.TempDir(), "tok")
	if err := os.WriteFile(bad, []byte("nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	flags[3] = bad
	code, _, errOut := ctl(t, "status", flags...)
	if code != 1 || !strings.Contains(errOut, "wrong LAN token") || !strings.Contains(errOut, "(from -hub)") {
		t.Errorf("%d %s", code, errOut)
	}
}

func TestRestartOverLAN(t *testing.T) {
	f := fakeHub()
	flags := lanHub(t, f)
	if code, out, errOut := ctl(t, "restart", flags...); code != 0 || out != "restarting\n" {
		t.Errorf("restart: %d %q %s", code, out, errOut)
	}
	if code, _, errOut := ctl(t, "restart", append([]string{"-now"}, flags...)...); code != 0 {
		t.Errorf("restart -now: %d %s", code, errOut)
	}
	if f.Called("RestartHub false") != 1 || f.Called("RestartHub true") != 1 {
		t.Errorf("calls %v", f.Calls)
	}
}

// The agent token can't restart the hub.
func TestRestartRefusesTheAgentToken(t *testing.T) {
	f := fakeHub()
	flags, info := lanHubInfo(t, f, api.WithAgentToken(nil))
	flags[len(flags)-1] = info.AgentTokenFile
	if code, _, errOut := ctl(t, "restart", flags...); code != 1 || !strings.Contains(errOut, "can't call RestartHub") {
		t.Errorf("restart with the agent token: %d %s", code, errOut)
	}
	if f.Called("RestartHub false") != 0 {
		t.Errorf("calls %v", f.Calls)
	}
}

func TestArgumentsAreCheckedBeforeDialing(t *testing.T) {
	// No hub anywhere: a usage error must come first.
	for cmd, args := range map[string][]string{
		"status": {"extra"}, "restart": {"now"}, "dispatch": nil, "transcript": {"a", "b"}, "queue": {"frob"},
	} {
		if code, _, _ := ctl(t, cmd, args...); code != 2 {
			t.Errorf("%s %v: code %d, want 2", cmd, args, code)
		}
	}
}

func TestResolveHub(t *testing.T) {
	home := t.TempDir()
	files := map[string]string{filepath.Join(home, ".config", "gh-hud", "hub-token"): "deftok\n", "/t/env": "envtok", "/t/empty": " \n"}
	o := osHooks{
		getenv: func(k string) string { return map[string]string{}[k] },
		readFile: func(p string) ([]byte, error) {
			if s, ok := files[p]; ok {
				return []byte(s), nil
			}
			return nil, os.ErrNotExist
		},
		home:   func() (string, error) { return home, nil },
		macApp: func() (string, string) { return "192.168.1.59:7377", "mactok" },
	}
	flags := func(hubv, tok string) hubFlags {
		sd := t.TempDir()
		return hubFlags{stateDir: &sd, hub: &hubv, tokenFile: &tok}
	}
	tg, err := resolveHub(flags("", ""), o)
	if err != nil || tg.url != "" || !strings.HasSuffix(tg.sock, api.SocketName) {
		t.Errorf("no -hub: %+v %v", tg, err)
	}
	tg, err = resolveHub(flags("hub.local:7377/", ""), o)
	if err != nil || tg.url != "http://hub.local:7377" || tg.token != "deftok" {
		t.Errorf("-hub with the default token file: %+v %v", tg, err)
	}
	tg, err = resolveHub(flags("mac", ""), o)
	if err != nil || tg.url != "http://192.168.1.59:7377" || tg.token != "mactok" {
		t.Errorf("-hub mac: %+v %v", tg, err)
	}
	o.getenv = func(k string) string {
		return map[string]string{envHub: "https://h:1", envTokenFile: "/t/env"}[k]
	}
	tg, err = resolveHub(flags("", ""), o)
	if err != nil || tg.url != "https://h:1" || tg.token != "envtok" || tg.from != "$"+envHub {
		t.Errorf("from the environment: %+v %v", tg, err)
	}
	if _, err = resolveHub(flags("", "/t/empty"), o); err == nil || !strings.Contains(err.Error(), "is empty") {
		t.Errorf("empty token file: %v", err)
	}
	if _, err = resolveHub(flags("", "/t/missing"), o); !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "-token-file /t/missing") {
		t.Errorf("missing token file: %v", err)
	}
	o.macApp = func() (string, string) { return "", "" }
	if _, err = resolveHub(flags("mac", ""), o); err == nil {
		t.Error("-hub mac with no Mac app settings: no error")
	}
}

// gh-hud comment shows what would post until -y, and posts as you; the
// agent token can list comment commands but not post one.
func TestCommentPostsOnlyWithYes(t *testing.T) {
	f := fakeHub()
	f.Comments = []dispatch.CommentChoice{
		{Name: "fs-code", Text: "/fs-code", Suggested: true, Reason: "triaged, not yet ready-to-code", Confirm: "/fs-code"},
	}
	f.Posted = dispatch.CommentEvent{Name: "fs-code", Ref: "acme/app#8", Text: "/fs-code", URL: "https://github.com/acme/app/issues/8#issuecomment-1"}
	flags, info := lanHubInfo(t, f, api.WithAgentToken(nil))

	code, out, errOut := ctl(t, "choices", append([]string{"acme/app#8"}, flags...)...)
	if code != 0 || !strings.Contains(out, "* fs-code") || !strings.Contains(out, "triaged, not yet ready-to-code") {
		t.Errorf("choices: %d %q %s", code, out, errOut)
	}
	code, out, errOut = ctl(t, "comment", append([]string{"fs-code", "acme/app#8"}, flags...)...)
	if code != 0 || !strings.Contains(out, "would post on acme/app#8") || f.Called("PostComment fs-code https://github.com/acme/app/issues/8") != 0 {
		t.Errorf("comment without -y: %d %q %s %v", code, out, errOut, f.Calls)
	}
	code, _, errOut = ctl(t, "comment", append([]string{"fs-retro", "acme/app#8"}, flags...)...)
	if code != 1 || !strings.Contains(errOut, "fs-retro doesn't apply to acme/app#8 (these do: fs-code)") {
		t.Errorf("comment fs-retro: %d %s", code, errOut)
	}
	code, out, errOut = ctl(t, "comment", append([]string{"fs-code", "acme/app#8", "-y"}, flags...)...)
	if code != 0 || !strings.Contains(out, "posted /fs-code on acme/app#8") || f.Called("PostComment fs-code https://github.com/acme/app/issues/8") != 1 {
		t.Errorf("comment -y: %d %q %s %v", code, out, errOut, f.Calls)
	}

	flags[len(flags)-1] = info.AgentTokenFile
	if code, out, _ := ctl(t, "choices", append([]string{"acme/app#8"}, flags...)...); code != 0 || !strings.Contains(out, "fs-code") {
		t.Errorf("choices with the agent token: %d %q", code, out)
	}
	if code, _, errOut := ctl(t, "comment", append([]string{"fs-code", "acme/app#8", "-y"}, flags...)...); code != 1 || !strings.Contains(errOut, "can't call PostComment") {
		t.Errorf("comment with the agent token: %d %s", code, errOut)
	}
	if f.Called("PostComment fs-code https://github.com/acme/app/issues/8") != 1 {
		t.Errorf("the agent token posted: %v", f.Calls)
	}
}
