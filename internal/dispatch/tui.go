package dispatch

// TUI dispatch mode: instead of headless `opencode run` (which cannot use
// the question tool, so agents can never ask and the auto-question plugin
// never sees a question), the agent runs as an interactive opencode TUI in
// its herdr pane. The TUI listens on a dispatch port, and gh-hud starts
// the command through its server (see tuiStartCommand). The TUI never
// exits on its own, so completion is read from herdr's agent state: a
// record is live while the agent is working or blocked (blocked includes
// auto-question deciding), and finished once it reports done (or idle after
// working). Finished panes are closed so the TUI does not linger; the
// session transcript stays in opencode. Outcomes and the after-run
// inspection are in finish.go.

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	modeRun = "run"
	modeTUI = "tui"

	// tuiStartGrace is how long a TUI may sit idle before it is first seen
	// working (startup, model warm-up) and still count as live.
	tuiStartGrace = 2 * time.Minute
	// tuiSessionSkew tolerates clock skew between the hub (StartedAt) and
	// the machine that created the opencode session.
	tuiSessionSkew = 30 * time.Second

	// registerGrace is how long a herdr run may be absent from the agent
	// list after launch (registration lag) before it counts as finished;
	// headlessMaxAge bounds which unfinished headless records are judged
	// at all, so records from before outcomes were read stay as they are.
	registerGrace  = time.Minute
	headlessMaxAge = 24 * time.Hour
)

// modeFor resolves the dispatch mode on m: the machine's own mode, else
// the top-level one. TUI mode needs the herdr runner.
func (d *Dispatcher) modeFor(m Machine) string {
	if d.o().Runner != "herdr" {
		return modeRun
	}
	if m.Mode != "" {
		return m.Mode
	}
	return d.o().Mode
}

// agentArgs builds the opencode argv passed after herdr's "--". A TUI
// starts idle on port; tuiStartCommand then runs the command through the
// TUI's server. (--prompt "/<command> <args>" reached the model as plain
// text, so the command's agent, model and subtask never applied.)
func agentArgs(mode, agent, title, command string, args []string, port int) []string {
	if mode != modeTUI {
		return append([]string{"run", "--agent", agent, "--title", title, "--command", command}, args...)
	}
	return []string{"--agent", agent, "--port", strconv.Itoa(port)}
}

// launchMarker is the pane text proving the agent command was typed.
func launchMarker(mode string) string {
	if mode == modeTUI {
		return "--port"
	}
	return "opencode run"
}

// tuiPort picks the port a dispatched TUI listens on. A clash with
// another server is caught by tuiServerReady's directory check.
func tuiPort() int {
	return tuiPortMin + rand.IntN(tuiPortSpan) //nolint:gosec // G404: a port, not a secret
}

// tuiPortOrDefault resolves the port a dispatched TUI listens on from
// the dispatcher's options: a configured TUIPort pins it (the
// injection seam of design D4 — a field, never a package var); 0
// keeps tuiPort's random pick in the dispatch range, the production
// default (FR-002: 41000-49000 stays the default when nothing is
// injected).
func tuiPortOrDefault(o Options) int {
	if o.TUIPort != 0 {
		return o.TUIPort
	}
	return tuiPort()
}

const (
	tuiPortMin  = 41000
	tuiPortSpan = 8000
	// tuiReadySecs bounds the wait for a fresh TUI's server.
	tuiReadySecs = 90
	// tuiStartedSecs bounds the wait for the command's first message.
	tuiStartedSecs = 60
	// tuiSelectSecs bounds the select-session attempts, a second apart.
	// A TUI loading plugins and MCP servers can take most of a minute to
	// subscribe to its events.
	tuiSelectSecs = 60
)

// tuiStartCommand runs command in the TUI listening on port on m, in a
// new session titled title that the TUI shows. Through the server API
// the command runs as a command (its agent, model and subtask apply)
// and the run keeps the TUI's question tool. Returns the session id.
func tuiStartCommand(ctx context.Context, m Machine, dir, paneID string, port int, agent, title, command string, args []string) (string, error) {
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	out, err := m.Run(ctx, dir, "sh", "-c", tuiReadyScript(base))
	if err != nil {
		return "", fmt.Errorf("tui server on port %d: %w", port, err)
	}
	if err := tuiServerDir(out, dir); err != nil {
		return "", err
	}
	if err := tuiHasCommand(ctx, m, dir, base, command); err != nil {
		return "", err
	}
	body, _ := json.Marshal(withAgent(map[string]string{"title": title}, agent))
	out, err = m.Run(ctx, dir, "curl", "-sf", "-m", "10", "-X", "POST", base+"/session", "-H", "content-type: application/json", "-d", string(body))
	if err != nil {
		return "", fmt.Errorf("tui create session: %w", err)
	}
	var sess struct {
		ID string `json:"id"`
	}
	if json.Unmarshal([]byte(out), &sess) != nil || !strings.HasPrefix(sess.ID, "ses") {
		return "", fmt.Errorf("tui create session: unexpected reply %q", truncateRunes(out, 200))
	}
	if err := tuiSelectSession(ctx, m, dir, base, paneID, sess.ID, title); err != nil {
		return sess.ID, err
	}
	cmd, _ := json.Marshal(withAgent(map[string]string{"command": command, "arguments": strings.Join(args, " ")}, agent))
	out, err = m.Run(ctx, dir, "sh", "-c", tuiCommandScript(base, sess.ID, string(cmd)))
	if err != nil {
		return sess.ID, fmt.Errorf("tui command: %w", err)
	}
	if err := tuiCommandResult(out); err != nil {
		return sess.ID, err
	}
	return sess.ID, nil
}

// tuiHasCommand checks the TUI knows command before a session is made
// for it: a missing command (a repo without the uf scaffold has no
// /uf.* commands) only answers the command request with a bare 500.
func tuiHasCommand(ctx context.Context, m Machine, dir, base, command string) error {
	out, err := m.Run(ctx, dir, "curl", "-sf", "-m", "10", base+"/command")
	if err != nil {
		return nil //nolint:nilerr // can't tell: let the command request answer
	}
	var cmds []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(out), &cmds) != nil || len(cmds) == 0 {
		return nil //nolint:nilerr // can't tell
	}
	for _, c := range cmds {
		if c.Name == command {
			return nil
		}
	}
	return &noCommandError{command: command, repo: filepath.Base(dir)}
}

// noCommandError is a dispatch whose command the repo doesn't have: no
// retry helps until the repo gains it, so auto dispatch stops on it.
type noCommandError struct{ command, repo string }

func (e *noCommandError) Error() string {
	return fmt.Sprintf("opencode has no /%s command in %s (is the repo scaffolded for it?)", e.command, e.repo)
}

// short is the reason the plan shows.
func (e *noCommandError) short() string {
	return fmt.Sprintf("no /%s in %s", e.command, e.repo)
}

// withAgent adds the agent to an API body when one is configured; an
// empty agent leaves opencode's default.
func withAgent(body map[string]string, agent string) map[string]string {
	if agent != "" {
		body["agent"] = agent
	}
	return body
}

// tuiReadyScript waits until the TUI's server answers and prints its
// /path reply.
func tuiReadyScript(base string) string {
	return "i=0; until p=$(curl -sf -m 2 " + shellQuote(base+"/path") + "); do i=$((i+1)); " +
		"[ $i -ge " + strconv.Itoa(tuiReadySecs) + " ] && { echo 'no answer' >&2; exit 1; }; sleep 1; done; printf '%s\n' \"$p\""
}

// tuiServerDir checks the server answering on the dispatch port is the
// TUI started in dir, not some other server that holds the port.
func tuiServerDir(out, dir string) error {
	var p struct {
		Directory string `json:"directory"`
		Worktree  string `json:"worktree"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &p); err != nil {
		return fmt.Errorf("tui server: unexpected /path reply %q", truncateRunes(out, 200))
	}
	if !samePath(p.Directory, dir) && !samePath(p.Worktree, dir) {
		return fmt.Errorf("tui server: port answered for %s, not %s", p.Directory, dir)
	}
	return nil
}

// tuiSelectSession shows session id in the TUI on paneID. The server
// answers before the TUI subscribes to its events, and a select posted
// in that gap is lost: the TUI stays on its home screen, herdr never sees
// it working, and the run reads as finished once the start grace ends
// (closing the pane mid-run). So the select is posted until herdr
// reports the session title as the pane's terminal title. A TUI with its
// terminal title turned off never shows it; it gets every attempt and
// the dispatch goes on.
func tuiSelectSession(ctx context.Context, m Machine, dir, base, paneID, id, title string) error {
	sel, _ := json.Marshal(map[string]string{"sessionID": id})
	until := time.Now().Add(tuiSelectSecs * time.Second)
	for time.Now().Before(until) {
		if _, err := m.Run(ctx, dir, "curl", "-sf", "-m", "5", "-X", "POST", base+"/tui/select-session", "-H", "content-type: application/json", "-d", string(sel)); err != nil {
			return fmt.Errorf("tui select session: %w", err)
		}
		if agents, _, err := herdrAgents(ctx, m); err == nil {
			for _, a := range agents {
				if a.PaneID == paneID && tuiTitleShown(a.TerminalTitle, title) {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return nil
}

// tuiTitleShown reports whether term is the terminal title opencode's TUI
// sets for a session titled title: "OC | <title>", cut to 37 characters
// plus "…" past 40.
func tuiTitleShown(term, title string) bool {
	rest, ok := strings.CutPrefix(term, "OC | ")
	if !ok || rest == "" {
		return false
	}
	if rest == title {
		return true
	}
	cut, ok := strings.CutSuffix(rest, "…")
	return ok && cut != "" && strings.HasPrefix(title, cut)
}

// tuiCommandScript posts the command to the session (already shown in
// the TUI by tuiSelectSession) and waits for its first message. The
// command request only returns when the run ends, so it is cut off
// after a few seconds (the run goes on in the server); a reply within
// that time is an error or a run that already ended, and is printed for
// tuiCommandResult. Then the session must hold a user message, proof
// the command started.
func tuiCommandScript(base, id, cmd string) string {
	return "r=$(curl -s -m 5 -w '\\n%{http_code}' -X POST " + shellQuote(base+"/session/"+id+"/command") + " -H 'content-type: application/json' -d " + shellQuote(cmd) + "); rc=$?\n" +
		"if [ $rc -ne 28 ]; then printf 'reply %s\\n%s\\n' \"$rc\" \"$r\"; exit 0; fi\n" +
		"i=0; until curl -sf -m 5 " + shellQuote(base+"/session/"+id+"/message") + " | grep -q '\"role\":\"user\"'; do i=$((i+1)); " +
		"[ $i -ge " + strconv.Itoa(tuiStartedSecs) + " ] && { echo 'never started'; exit 0; }; sleep 1; done; echo started"
}

// tuiCommandResult reads tuiCommandScript's output.
func tuiCommandResult(out string) error {
	out = strings.TrimSpace(out)
	switch {
	case out == "started":
		return nil
	case out == "never started":
		return fmt.Errorf("tui command: no message after %ds", tuiStartedSecs)
	case strings.HasPrefix(out, "reply "):
		lines := strings.Split(out, "\n")
		code := lines[len(lines)-1]
		if code == "200" {
			return nil // ran to the end within the request
		}
		return fmt.Errorf("tui command: HTTP %s: %s", code, truncateRunes(strings.Join(lines[1:len(lines)-1], " "), 300))
	}
	return fmt.Errorf("tui command: unexpected output %q", truncateRunes(out, 200))
}

type tuiPhase int

const (
	tuiLive     tuiPhase = iota // working, blocked, or still starting
	tuiFinished                 // TUI is up and done; close its pane
	tuiGone                     // the TUI process is no longer in the pane
)

// tuiPhaseOf classifies a TUI record against its machine's live agents.
func tuiPhaseOf(r Record, agents []herdrAgent, now time.Time) tuiPhase {
	for _, a := range agents {
		if a.PaneID != r.PaneID {
			continue
		}
		switch a.Status {
		case "working", "blocked":
			return tuiLive
		case "done":
			return tuiFinished
		}
		// idle or unknown: starting up, or finished and since viewed.
		if !r.Worked && now.Sub(r.StartedAt) < tuiStartGrace {
			return tuiLive
		}
		return tuiFinished
	}
	if !r.Worked && registering(r, now) {
		return tuiLive
	}
	return tuiGone
}

// registering reports whether r launched so recently that its agent may
// not be in herdr's list yet, so its absence doesn't mean it ended.
func registering(r Record, now time.Time) bool {
	return now.Sub(r.StartedAt) < registerGrace
}

// paneKey identifies a herdr pane across machines.
func paneKey(machine, pane string) string {
	return machine + "|" + pane
}

// observeAgents runs on every fresh agent snapshot: it tracks how long
// agents have been blocked, marks TUI records that reached working, and
// hands finished TUI records to finishTUI. Machines whose herdr did not
// answer are skipped, so an outage never reads as "agent gone".
func (d *Dispatcher) observeAgents(snaps map[string]agentSnapshot) {
	if !d.owns() {
		return // the owner finishes runs; a follower only shows them
	}
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.blockedSince == nil {
		d.blockedSince = map[string]time.Time{}
		d.tuiBusy = map[string]bool{}
	}
	seen := map[string]bool{}
	for mk, snap := range snaps {
		if !snap.ok {
			for k := range d.blockedSince {
				if strings.HasPrefix(k, mk+"|") {
					seen[k] = true // unknown: keep the timer
				}
			}
			continue
		}
		for _, a := range snap.agents {
			if a.Status != "blocked" {
				continue
			}
			k := paneKey(mk, a.PaneID)
			seen[k] = true
			if _, ok := d.blockedSince[k]; !ok {
				d.blockedSince[k] = now
			}
		}
	}
	for k := range d.blockedSince {
		if !seen[k] {
			delete(d.blockedSince, k)
		}
	}

	dirty := false
	d.reapLeanLocked(now)
	for i := range d.records {
		r := &d.records[i]
		if r.Runner != "herdr" || r.Agent != "" || finished(*r) {
			continue // a lean run is reapLeanLocked's
		}
		snap, ok := snaps[r.Machine]
		if !ok || !snap.ok {
			continue
		}
		k := paneKey(r.Machine, r.PaneID)
		if r.Mode != modeTUI {
			// Headless run: finished once its agent left the pane. Old
			// records (from before outcomes were read) and runs still
			// registering are left alone.
			if now.Sub(r.StartedAt) > headlessMaxAge || recordLive(*r, snap.agents) || d.tuiBusy[k] {
				continue
			}
			d.tuiBusy[k] = true
			go d.finishRecord(*r, nil, false)
			continue
		}
		phase := tuiPhaseOf(*r, snap.agents, now)
		if phase == tuiLive {
			for _, a := range snap.agents {
				if a.PaneID == r.PaneID && (a.Status == "working" || a.Status == "blocked") && !r.Worked {
					r.Worked, dirty = true, true
				}
			}
			if r.Worked && r.SessionID == "" && !d.tuiBusy[k] {
				d.tuiBusy[k] = true
				go d.resolveTUISession(*r)
			}
			continue
		}
		if !d.tuiBusy[k] {
			d.tuiBusy[k] = true
			go d.finishRecord(*r, nil, phase == tuiFinished)
		}
	}
	d.rereadsLocked(snaps, now)
	if dirty {
		_ = d.saveStateLocked()
	}
}

// blockedAt reports when the agent in a pane was first seen blocked.
func (d *Dispatcher) blockedAt(machine, pane string) time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.blockedSince[paneKey(machine, pane)]
}

// sameRecord matches a stored record to a copy taken earlier.
func sameRecord(a, b Record) bool {
	return a.Machine == b.Machine && a.PaneID == b.PaneID && a.StartedAt.Equal(b.StartedAt)
}

// resolveTUISession links a running TUI record to its session so the
// sessions panel can join it while it runs.
func (d *Dispatcher) resolveTUISession(r Record) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	id, _ := d.findSession(ctx, d.machineFor(r.Machine), r)
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.tuiBusy, paneKey(r.Machine, r.PaneID))
	if id == "" {
		return
	}
	for i := range d.records {
		if sameRecord(d.records[i], r) && d.records[i].SessionID == "" {
			d.records[i].SessionID = id
			_ = d.saveStateLocked()
		}
	}
}

// exportSession returns `opencode export <id>` run in dir on m. opencode
// exits before a piped stdout drains, so piped output stops at the pipe
// buffer (64 KiB remote, 128 KiB local) and never parses; the export is
// written to a temp file and read back instead.
func exportSession(ctx context.Context, m Machine, dir, id string) (string, error) {
	if !m.Local {
		script := "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
			"t=$(mktemp) || exit 1\n" +
			"opencode export " + shellQuote(id) + " >\"$t\"; rc=$?\n" +
			"cat \"$t\"; rm -f \"$t\"; exit $rc"
		return m.runScript(ctx, script)
	}
	f, err := os.CreateTemp("", "gh-hud-export-*.json")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	cmd := exec.CommandContext(ctx, opencodeBinary(), "export", id)
	cmd.Dir = dir
	cmd.Stdout = f
	var errb strings.Builder
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("opencode export: %s", msg)
	}
	data, err := os.ReadFile(f.Name())
	return string(data), err
}
