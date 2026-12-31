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
	crand "crypto/rand"
	"encoding/hex"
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
//
// The argv is version-dispatched (design D5): major 1 keeps the shapes
// every v1 pane has always run, byte for byte. On major 2 a TUI pane hosts
// the v2 server itself — `serve`, bound to loopback on the v1-chosen port
// (FR-005); there is no --agent flag, because the agent is set per session
// at create time through the server API (withAgent below). A headless v2
// run has no --command flag to expand a command, so the invocation travels
// as the positional message "/<command> <args>"; --standalone keeps the
// run in its own process, where the dispatch's confinement env
// (OPENCODE_PERMISSION and the config-content mapping, FR-003/FR-004)
// applies — a shared background service would ignore it.
func agentArgs(mode string, major int, agent, title, command string, args []string, port int) []string {
	if mode != modeTUI {
		if major == 2 {
			msg := "/" + command
			if len(args) > 0 {
				msg += " " + strings.Join(args, " ")
			}
			return []string{"run", "--standalone", "--agent", agent, "--title", title, msg}
		}
		return append([]string{"run", "--agent", agent, "--title", title, "--command", command}, args...)
	}
	if major == 2 {
		return []string{"serve", "--hostname", "127.0.0.1", "--port", strconv.Itoa(port)}
	}
	return []string{"--agent", agent, "--port", strconv.Itoa(port)}
}

// tuiPassword is the password a v2 dispatch's server requires: fresh per
// dispatch, so one pane's server never accepts another's requests. v1 has
// no password; only the v2 TUI pane asks for one.
func tuiPassword() (string, error) {
	b := make([]byte, 18)
	if _, err := crand.Read(b); err != nil {
		return "", fmt.Errorf("generate v2 server password: %w", err)
	}
	return hex.EncodeToString(b), nil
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
	// tuiSelectSecs bounds the select-session attempts, a second apart.
	// A TUI loading plugins and MCP servers can take most of a minute to
	// subscribe to its events.
	tuiSelectSecs = 60
)

// tuiTiming bounds a TUI dispatch's waits: readySecs for a fresh TUI's
// server, startedSecs for the command's first message, and commandWait
// for the v2 wait for the command to register (builtins load before
// project commands). It rides the Dispatcher (tuiWaits) rather than
// living in package vars, so tests shorten the refusal waits per
// instance instead of mutating shared state (CS-007).
type tuiTiming struct {
	readySecs   int
	startedSecs int
	commandWait time.Duration
}

const (
	tuiReadyDefaultSecs   = 90
	tuiStartedDefaultSecs = 60
	tuiCommandDefaultWait = 15 * time.Second
)

// defaultTUITiming is the production timing direct callers pass when
// they have no dispatcher to resolve through.
func defaultTUITiming() tuiTiming {
	return tuiTiming{
		readySecs:   tuiReadyDefaultSecs,
		startedSecs: tuiStartedDefaultSecs,
		commandWait: tuiCommandDefaultWait,
	}
}

// tuiWaits resolves this dispatcher's timing, filling any unset field
// with its production default: tests inject only the bounds they need
// to shorten, and a zero-value Dispatcher still gets the real waits.
func (d *Dispatcher) tuiWaits() tuiTiming {
	tm := d.timing
	if tm.readySecs <= 0 {
		tm.readySecs = tuiReadyDefaultSecs
	}
	if tm.startedSecs <= 0 {
		tm.startedSecs = tuiStartedDefaultSecs
	}
	if tm.commandWait <= 0 {
		tm.commandWait = tuiCommandDefaultWait
	}
	return tm
}

// tuiStartCommand runs command in the TUI listening on port on m, in a
// new session titled title that the TUI shows. Through the server API
// the command runs as a command (its agent, model and subtask apply)
// and the run keeps the TUI's question tool. Returns the session id.
//
// The flow is version-dispatched (design D5). v1 talks to a TUI's server
// without authentication and shows the session in the pane
// (tuiSelectSession). A v2 pane hosts the server (`serve`) with Basic
// auth (username opencode, password from the dispatch, FR-005): every
// request carries the credentials, the directory check reads
// /api/command's location instead of /path, the session id sits under
// "data", and there is no select endpoint — nothing interactive runs in
// the pane, so the command starts in the session the API made.
func tuiStartCommand(ctx context.Context, m Machine, dir, paneID string, port int, major int, password, agent, title, command string, args []string, tm tuiTiming) (string, error) {
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	auth := tuiAuth(major, password)
	out, err := m.Run(ctx, dir, "sh", "-c", tuiReadyScript(base, major, password, tm.readySecs))
	if err != nil {
		return "", fmt.Errorf("tui server on port %d: %w", port, err)
	}
	if err := tuiServerDir(out, dir, major); err != nil {
		return "", err
	}
	if err := tuiHasCommand(ctx, m, dir, base, command, major, auth, tm.commandWait); err != nil {
		return "", err
	}
	id, err := tuiCreateSession(ctx, m, dir, base, paneID, major, auth, agent, title)
	if err != nil {
		return id, err
	}
	return tuiRunCommand(ctx, m, dir, base, id, major, password, agent, command, args, tm)
}

// tuiAuth is the Basic-auth credential a major's requests carry: v2's
// server demands it (username opencode, password from the dispatch,
// FR-005); v1 has no authentication, so its requests carry none.
func tuiAuth(major int, password string) string {
	if major == 2 {
		return "opencode:" + password
	}
	return ""
}

// tuiCreateSession posts the session-create request the major demands and
// returns its id; a v1 TUI also shows the session in the pane
// (tuiSelectSession). A create failure leaves the id empty; a select
// failure still returns the id alongside the error.
func tuiCreateSession(ctx context.Context, m Machine, dir, base, paneID string, major int, auth, agent, title string) (string, error) {
	body, _ := json.Marshal(withAgent(map[string]string{"title": title}, agent))
	curl := []string{"curl", "-sf", "-m", "10", "-X", "POST", base + sessionPath(major), "-H", "content-type: application/json", "-d", string(body)}
	if major == 2 {
		curl = append(curl, "-u", auth)
	}
	out, err := m.Run(ctx, dir, curl...)
	if err != nil {
		return "", fmt.Errorf("tui create session: %w", err)
	}
	var sess struct {
		ID   string `json:"id"`
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(out), &sess) != nil || !sessionIDPrefix(major, sess.ID, sess.Data.ID) {
		return "", fmt.Errorf("tui create session: unexpected reply %q", truncateRunes(out, 200))
	}
	id := sess.ID
	if major == 2 {
		id = sess.Data.ID
	}
	if major == 1 {
		if err := tuiSelectSession(ctx, m, dir, base, paneID, id, title); err != nil {
			return id, err
		}
	}
	return id, nil
}

// tuiRunCommand starts command in session id through the server API, so
// the command's agent, model and subtask apply, and checks the reply
// (tuiCommandResult). The id rides every error so a caller can retry in
// the same session.
func tuiRunCommand(ctx context.Context, m Machine, dir, base, id string, major int, password, agent, command string, args []string, tm tuiTiming) (string, error) {
	cmdBody := v2CommandBody(map[string]string{}, command, args, major)
	if major == 1 {
		cmdBody = withAgent(cmdBody, agent)
	}
	cmd, _ := json.Marshal(cmdBody)
	out, err := m.Run(ctx, dir, "sh", "-c", tuiCommandScript(base, id, string(cmd), major, password, tm.startedSecs))
	if err != nil {
		return id, fmt.Errorf("tui command: %w", err)
	}
	if err := tuiCommandResult(out, tm.startedSecs); err != nil {
		return id, err
	}
	return id, nil
}

// sessionPath is the session-create endpoint for a major.
func sessionPath(major int) string {
	if major == 2 {
		return "/api/session"
	}
	return "/session"
}

// sessionIDPrefix reports whether either decoded id field is a session id
// for major's reply shape (v2 nests the id under "data").
func sessionIDPrefix(major int, v1ID, v2ID string) bool {
	switch major {
	case 1:
		return strings.HasPrefix(v1ID, "ses")
	case 2:
		return strings.HasPrefix(v2ID, "ses")
	}
	return false
}

// v2CommandBody builds the command-request body for a major: v1 sends
// {"command", "arguments"} and v2 {"name", "text"} (the agent rides the
// session, not the command). The caller layers withAgent on top; a v2
// session already carries its agent from create time.
func v2CommandBody(body map[string]string, command string, args []string, major int) map[string]string {
	if major == 2 {
		body["name"] = command
		body["text"] = strings.Join(args, " ")
		return body
	}
	body["command"] = command
	body["arguments"] = strings.Join(args, " ")
	return body
}

// tuiHasCommand checks the TUI knows command before a session is made
// for it: a missing command (a repo without the uf scaffold has no
// /uf.* commands) only answers the command request with a bare 500.
//
// A v2 server answers before its command registry finishes loading —
// the builtins register a beat before the project's markdown commands
// (measured against the pinned binary: builtins ~0.6s, .opencode/command
// ~0.9s after boot) — and a dispatch posts its command the moment the
// server answers. So on major 2 the check waits for the command to
// register instead of reading one too-early list, and only then rules:
// a list that was read and lacks the command is the scaffold error
// below; a list that never read is still "can't tell", and the command
// request answers. v1's TUI has no such window: one read decides.
func tuiHasCommand(ctx context.Context, m Machine, dir, base, command string, major int, auth string, commandWait time.Duration) error {
	deadline := time.Now().Add(commandWait)
	sawList := false
	for {
		curl := []string{"curl", "-sf", "-m", "10", base + commandPath(major)}
		if major == 2 {
			curl = append(curl, "-u", auth)
		}
		out, err := m.Run(ctx, dir, curl...)
		if err == nil {
			if names := commandNames(out, major); len(names) > 0 {
				sawList = true
				for _, n := range names {
					if n == command {
						return nil
					}
				}
			}
		}
		if major != 2 || !time.Now().Before(deadline) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !sawList {
		return nil //nolint:nilerr // can't tell: let the command request answer
	}
	return &noCommandError{command: command, repo: filepath.Base(dir)}
}

// commandNames reads the command list the /command (v1) or /api/command
// (v2) endpoint returned; nil when the reply can't be read, which
// callers treat as "can't tell" rather than a missing command.
func commandNames(out string, major int) []string {
	var names []string
	if major == 2 {
		var v2 struct {
			Data []struct {
				Name string `json:"name"`
			} `json:"data"`
		}
		if json.Unmarshal([]byte(out), &v2) != nil {
			return nil
		}
		for _, c := range v2.Data {
			names = append(names, c.Name)
		}
		return names
	}
	var cmds []struct {
		Name string `json:"name"`
	}
	if json.Unmarshal([]byte(out), &cmds) != nil {
		return nil
	}
	for _, c := range cmds {
		names = append(names, c.Name)
	}
	return names
}

// commandPath is the command-list endpoint for a major.
func commandPath(major int) string {
	if major == 2 {
		return "/api/command"
	}
	return "/command"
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

// tuiReadyScript waits until the TUI's server answers and prints the
// reply tuiServerDir checks: v1's /path, or v2's auth'd /api/command.
// A v2 refusal is told apart from a wait: a 401 never becomes a 200, so
// it fails fast as an authentication refusal instead of burning the
// whole readiness bound.
func tuiReadyScript(base string, major int, password string, readySecs int) string {
	if major == 2 {
		auth := shellQuote("opencode:" + password)
		url := shellQuote(base + "/api/command")
		return "i=0; while :; do\n" +
			"code=$(curl -s -o /dev/null -w '%{http_code}' -m 2 -u " + auth + " " + url + ")\n" +
			"if [ \"$code\" = 200 ]; then curl -sf -m 5 -u " + auth + " " + url + " && exit 0; fi\n" +
			"if [ \"$code\" = 401 ] || [ \"$code\" = 403 ]; then echo 'refused: authentication failed' >&2; exit 1; fi\n" +
			"i=$((i+1)); [ $i -ge " + strconv.Itoa(readySecs) + " ] && { echo 'no answer' >&2; exit 1; }; sleep 1\ndone"
	}
	return "i=0; until p=$(curl -sf -m 2 " + shellQuote(base+"/path") + "); do i=$((i+1)); " +
		"[ $i -ge " + strconv.Itoa(readySecs) + " ] && { echo 'no answer' >&2; exit 1; }; sleep 1; done; printf '%s\\n' \"$p\""
}

// tuiServerDir checks the server answering on the dispatch port is the
// TUI started in dir, not some other server that holds the port. v2
// reports its directory inside /api/command's location.
func tuiServerDir(out, dir string, major int) error {
	if major == 2 {
		var p struct {
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		}
		if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &p); err != nil {
			return fmt.Errorf("tui server: unexpected /api/command reply %q", truncateRunes(out, 200))
		}
		if !samePath(p.Location.Directory, dir) {
			return fmt.Errorf("tui server: port answered for %s, not %s", p.Location.Directory, dir)
		}
		return nil
	}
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
// the TUI by tuiSelectSession) and waits for its first message.
//
// v1's command request only returns when the run ends, so it is cut off
// after a few seconds (the run goes on in the server); a reply within
// that time is an error or a run that already ended, and is printed for
// tuiCommandResult.
//
// v2's command request answers 204 No Content as soon as the run is
// accepted (it goes on in the server; that is the endpoint's only
// success code, per its OpenAPI), so it is posted whole: anything else
// is the refusal itself. Then the session must hold a user message,
// proof the command started — v2 spells the message kind "type":"user"
// where v1 said "role":"user".
func tuiCommandScript(base, id, cmd string, major int, password string, startedSecs int) string {
	if major == 2 {
		auth := shellQuote("opencode:" + password)
		return "r=$(curl -s -m 10 -w '\\n%{http_code}' -u " + auth + " -X POST " + shellQuote(base+"/api/session/"+id+"/command") + " -H 'content-type: application/json' -d " + shellQuote(cmd) + "); rc=$?\n" +
			"code=$(printf '%s\\n' \"$r\" | tail -n 1)\n" +
			"if [ $rc -ne 0 ] || [ \"$code\" != 204 ]; then printf 'reply %s\\n%s\\n' \"$code\" \"$r\"; exit 0; fi\n" +
			"i=0; until curl -sf -m 5 -u " + auth + " " + shellQuote(base+"/api/session/"+id+"/message") + " | grep -q '\"type\":\"user\"'; do i=$((i+1)); " +
			"[ $i -ge " + strconv.Itoa(startedSecs) + " ] && { echo 'never started'; exit 0; }; sleep 1; done; echo started"
	}
	return "r=$(curl -s -m 5 -w '\\n%{http_code}' -X POST " + shellQuote(base+"/session/"+id+"/command") + " -H 'content-type: application/json' -d " + shellQuote(cmd) + "); rc=$?\n" +
		"if [ $rc -ne 28 ]; then printf 'reply %s\\n%s\\n' \"$rc\" \"$r\"; exit 0; fi\n" +
		"i=0; until curl -sf -m 5 " + shellQuote(base+"/session/"+id+"/message") + " | grep -q '\"role\":\"user\"'; do i=$((i+1)); " +
		"[ $i -ge " + strconv.Itoa(startedSecs) + " ] && { echo 'never started'; exit 0; }; sleep 1; done; echo started"
}

// tuiCommandResult reads tuiCommandScript's output.
func tuiCommandResult(out string, startedSecs int) error {
	out = strings.TrimSpace(out)
	switch {
	case out == "started":
		return nil
	case out == "never started":
		return fmt.Errorf("tui command: no message after %ds", startedSecs)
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
		d.subagentSince = map[string]time.Time{}
		d.subagentBusy = map[string]bool{}
	}
	d.trackBlockedSince(snaps, now)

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
			d.observeHeadless(r, k, snap, now)
			continue
		}
		if d.observeTUI(r, k, snap, now) {
			dirty = true
		}
	}
	d.rereadsLocked(snaps, now)
	if dirty {
		_ = d.saveStateLocked()
	}
}

// trackBlockedSince maintains the first-seen-blocked timers: d.mu must be
// held. A machine whose snapshot is unknown keeps its timers (an outage
// never reads as "agent gone"); a blocked agent's timer starts when first
// seen and is dropped once no snapshot reports it blocked any more.
func (d *Dispatcher) trackBlockedSince(snaps map[string]agentSnapshot, now time.Time) {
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
}

// observeHeadless finishes a headless record once its agent left the pane:
// d.mu must be held. Old records (from before outcomes were read) and runs
// still registering are left alone. On v2 the pane is not the whole story:
// the run finishes only once its subagents are finished too (FR-008,
// gateSubagents in v2finish.go).
func (d *Dispatcher) observeHeadless(r *Record, k string, snap agentSnapshot, now time.Time) {
	if now.Sub(r.StartedAt) > headlessMaxAge || recordLive(*r, snap.agents) || d.tuiBusy[k] {
		return
	}
	if d.gateSubagents(*r, k, false) {
		return
	}
	d.tuiBusy[k] = true
	go func(rec Record) {
		d.finishRecord(rec, nil, false)
		d.signalGate()
	}(*r)
}

// observeTUI advances one running TUI record, d.mu held, and reports
// whether the record changed and so the state must be saved. A live TUI
// only records that it worked (the save); a TUI past its live phase is
// handed to finishTUI once, guarded by tuiBusy so observeAgents and
// resolveTUISession never finish or resolve the same record twice.
func (d *Dispatcher) observeTUI(r *Record, k string, snap agentSnapshot, now time.Time) bool {
	phase := tuiPhaseOf(*r, snap.agents, now)
	if phase == tuiLive {
		return d.observeTUILive(r, k, snap)
	}
	if !d.tuiBusy[k] {
		if d.gateSubagents(*r, k, phase == tuiFinished) {
			return false
		}
		d.tuiBusy[k] = true
		go func(rec Record) {
			d.finishRecord(rec, nil, phase == tuiFinished)
			d.signalGate()
		}(*r)
	}
	return false
}

// observeTUILive advances a TUI still in its live phase, d.mu held: it
// records that the pane's agent worked and links the run to its session
// once, and reports whether the record changed and so the state must be
// saved.
func (d *Dispatcher) observeTUILive(r *Record, k string, snap agentSnapshot) bool {
	dirty := markTUIWorked(r, snap)
	if r.Worked && r.SessionID == "" && !d.tuiBusy[k] {
		d.tuiBusy[k] = true
		go d.resolveTUISession(*r)
	}
	return dirty
}

// markTUIWorked records that the pane's agent has done work — the only
// thing a live TUI records — and reports whether the record changed.
func markTUIWorked(r *Record, snap agentSnapshot) bool {
	dirty := false
	for _, a := range snap.agents {
		if a.PaneID == r.PaneID && (a.Status == "working" || a.Status == "blocked") && !r.Worked {
			r.Worked = true
			dirty = true
		}
	}
	return dirty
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
	d.clearSubagentGate(paneKey(r.Machine, r.PaneID))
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

// exportSession returns the session's transcript export run in dir on m,
// with the argv the machine's opencode major demands (design D5): v1's
// `opencode export <id>` unchanged, v2 `--standalone session export <id>`
// — a v2 CLI without --standalone waits on the background service, which
// a dispatch machine does not run, and never returns (measured against
// the pinned binary). opencode exits before a piped stdout drains, so
// piped output stops at the pipe buffer (64 KiB remote, 128 KiB local)
// and never parses; the export is written to a temp file and read back
// instead.
func exportSession(ctx context.Context, m Machine, dir, id string, major int) (string, error) {
	argv := []string{"export", id}
	if major == 2 {
		argv = []string{"--standalone", "session", "export", id}
	}
	if !m.Local {
		run := "opencode export " + shellQuote(id)
		if major == 2 {
			run = "opencode --standalone session export " + shellQuote(id)
		}
		script := "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
			"t=$(mktemp) || exit 1\n" +
			run + " >\"$t\"; rc=$?\n" +
			"cat \"$t\"; rm -f \"$t\"; exit $rc"
		return m.runScript(ctx, script)
	}
	f, err := os.CreateTemp("", "gh-hud-export-*.json")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	cmd := exec.CommandContext(ctx, opencodeBinary(), argv...)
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
