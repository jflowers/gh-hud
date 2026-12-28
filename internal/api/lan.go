package api

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	"github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1/ghhudv1connect"
	"github.com/jflowers/gh-hud/internal/hub"
)

// The Mac app on another Mac reaches the hub over the local network when
// [hub] lan names an address ("0.0.0.0:7377"). It can't read hub.json, so
// it sends the LAN token instead: made once, kept in the state directory
// (readable by you alone) and the same across restarts, so you copy it to
// each Mac once. Calls must also come from a private network address
// (your LAN, a VPN such as Tailscale), never the open internet. The API is
// plain HTTP: anyone on the same network can read the traffic, token
// included, so turn this on only on a network you trust.

// LANTokenName is the file in the state directory holding the LAN token.
const LANTokenName = "lan-token"

// AgentTokenName is the file in the state directory holding the agent
// token: the LAN token's limited sibling, for agents and scripts that read
// the hub and dispatch but must leave your decisions to you.
const AgentTokenName = "agent-token"

// LANToken returns the hub's LAN token, making it (0600) the first time.
func LANToken(dir string) (string, error) { return keptToken(dir, LANTokenName) }

// AgentToken returns the hub's agent token, making it (0600) the first
// time.
func AgentToken(dir string) (string, error) { return keptToken(dir, AgentTokenName) }

// keptToken returns the token in dir/name, making it the first time.
func keptToken(dir, name string) (string, error) {
	file := filepath.Join(dir, name)
	if b, err := os.ReadFile(file); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	t, err := NewToken()
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(file, []byte(t+"\n"), 0o600); err != nil {
		return "", err
	}
	return t, nil
}

// cgnat is 100.64.0.0/10, where Tailscale and carrier NAT put devices.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// privatePeer says whether a caller's address ("ip:port") is on a private
// network: loopback, RFC 1918, link-local, IPv6 unique local, or 100.64/10.
func privatePeer(addr string) bool {
	ap, err := netip.ParseAddrPort(addr)
	if err != nil {
		return false
	}
	ip := ap.Addr().Unmap()
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || cgnat.Contains(ip)
}

// agentCalls are what the agent token may call: reading the hub and its
// decision log, starting and queueing work, enrolling, rereading or
// dropping epics, driving the fleet and toolkit rollouts, starting or
// cancelling Dewey reindex passes, and pruning branches. Everything else
// is yours: approving epic plans and supervisor proposals, clearing gates,
// opening windows on the hub, and nudging maintainers (it pings people in
// Slack in your name).
// A procedure added to the API is refused until it is listed here.
var agentCalls = map[string]bool{
	ghhudv1connect.HubServiceGetSnapshotProcedure: false,
	ghhudv1connect.HubServiceSubscribeProcedure:   false,
	ghhudv1connect.HubServiceMenuChoicesProcedure: false,
	ghhudv1connect.HubServiceItemChoicesProcedure: false,
	ghhudv1connect.HubServiceExplainItemProcedure: false,
	// CommentChoices only reads; PostComment is left out on purpose: a
	// comment command speaks for you (a maintainer's /ok-to-test says you
	// reviewed the commit).
	ghhudv1connect.HubServiceCommentChoicesProcedure: false,
	ghhudv1connect.HubServiceQueueChoicesProcedure:   false,
	ghhudv1connect.HubServiceReadPaneProcedure:       false,
	ghhudv1connect.HubServiceTranscriptProcedure:     false,
	ghhudv1connect.HubServiceNudgeStatusProcedure:    false,
	// The decision log only reads, and the spec grants the agent that
	// read (specs/258: "an owner or an agent with read access").
	ghhudv1connect.HubServiceListDecisionsProcedure: false,
	// ReleasePlan only reads; CutRelease is left out on purpose: a
	// release is yours.
	ghhudv1connect.HubServiceReleasePlanProcedure: false,
	// SnoozeRelease only holds work: an agent may put a due release off.
	ghhudv1connect.HubServiceSnoozeReleaseProcedure: true,
	// true: it changes something, so the hub logs it.
	ghhudv1connect.HubServiceRefreshProcedure:    true,
	ghhudv1connect.HubServiceDispatchProcedure:   true,
	ghhudv1connect.HubServiceStartProcedure:      true,
	ghhudv1connect.HubServiceReinspectProcedure:  true,
	ghhudv1connect.HubServiceEnqueueProcedure:    true,
	ghhudv1connect.HubServiceUnqueueProcedure:    true,
	ghhudv1connect.HubServiceCancelRunProcedure:  true,
	ghhudv1connect.HubServiceSkipAutoProcedure:   true,
	ghhudv1connect.HubServiceMoveQueuedProcedure: true,
	ghhudv1connect.HubServiceEnrollEpicProcedure: true,
	ghhudv1connect.HubServiceRereadEpicProcedure: true,
	ghhudv1connect.HubServiceDropEpicProcedure:   true,
	// Operating the fleet: each still goes through its own gates (the
	// rollout drains a machine first, a pass skips busy vaults, pruning
	// deletes only branches whose PR is merged or closed), and a toolkit
	// rollout ends in pin PRs that you merge.
	ghhudv1connect.HubServiceFleetControlProcedure:   true,
	ghhudv1connect.HubServiceToolkitRolloutProcedure: true,
	ghhudv1connect.HubServiceToolkitControlProcedure: true,
	ghhudv1connect.HubServiceDeweyReindexProcedure:   true,
	ghhudv1connect.HubServicePruneBranchesProcedure:  true,
}

// callName is a procedure's method name ("Dispatch").
func callName(proc string) string { return proc[strings.LastIndex(proc, "/")+1:] }

// lanCheck refuses calls from outside private networks or without the
// LAN token. With agent set, it also takes the agent token, for the calls
// agentCalls allows; logf (when set) hears of every agent call that
// changes something and every one refused.
func lanCheck(token, agent string, logf func(string, ...any)) checkInterceptor {
	return lanCheckLive(func() string { return token }, func() string { return agent }, logf)
}

// lanCheckLive is lanCheck with the tokens read at each call, so a
// replaced token file applies at once.
func lanCheckLive(token, agent func() string, logf func(string, ...any)) checkInterceptor {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return func(ctx context.Context, addr string, h http.Header) (context.Context, error) {
		if !privatePeer(addr) {
			return nil, connect.NewError(connect.CodePermissionDenied, errors.New("the hub's LAN listener only answers private network addresses"))
		}
		want := []byte("Bearer " + token())
		var wantAgent []byte
		if a := agent(); a != "" {
			wantAgent = []byte("Bearer " + a)
		}
		got := []byte(h.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) == 1 {
			// The LAN token file is 0600 in the hub's state
			// directory: whoever holds it is the owner (FR-018).
			return hub.WithCaller(ctx, hub.CallerOwner), nil
		}
		if wantAgent == nil || subtle.ConstantTimeCompare(got, wantAgent) != 1 {
			return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("missing or wrong LAN token (see "+LANTokenName+" in the hub's state directory)"))
		}
		proc := procedure(ctx)
		changes, ok := agentCalls[proc]
		if !ok {
			logf("agent token: refused %s from %s", callName(proc), addr)
			return nil, connect.NewError(connect.CodePermissionDenied, fmt.Errorf("the agent token can't call %s: that's for you (the Mac app, or gh-hud on the hub)", callName(proc)))
		}
		if changes {
			logf("agent token: %s from %s", callName(proc), addr)
		}
		// The agent token's caller, vouched for what survives the
		// partition above — never a case action, which this very
		// verdict gates out of the handler (FR-018).
		return hub.WithCaller(ctx, hub.CallerAgent), nil
	}
}

// LANInfo is what ServeLAN tells you once it listens.
type LANInfo struct {
	// URLs are addresses another Mac can try: the machine's .local name,
	// then its private IPv4 addresses.
	URLs []string
	// TokenFile holds the token apps send.
	TokenFile string
	// AgentTokenFile holds the agent token; "" when it's off.
	AgentTokenFile string
}

// LANOption configures ServeLAN.
type LANOption func(*lanOptions)

type lanOptions struct {
	agent bool
	logf  func(string, ...any)
	// serve are the ServeOptions handed through to the listener
	// ServeLAN builds — WithAuditWriter is what reaches it this way,
	// through the LANOptions of its own this listener takes.
	serve []ServeOption
}

// WithAgentToken has ServeLAN also take the agent token (agent-token in
// the state directory, made the first time), for the calls agentCalls
// allows. logf hears of the agent's calls that change something and of
// the ones refused.
func WithAgentToken(logf func(string, ...any)) LANOption {
	return func(o *lanOptions) { o.agent, o.logf = true, logf }
}

// WithServeOptions passes ServeOptions through to the listener ServeLAN
// builds (WithAuditWriter — the record's durable writer, T065 — reaches
// the LAN listener this way).
func WithServeOptions(opts ...ServeOption) LANOption {
	return func(o *lanOptions) { o.serve = opts }
}

// ServeLAN listens on addr and serves b to other machines on the local
// network, with the LAN token, until ctx ends. ready gets where to reach
// it.
func ServeLAN(ctx context.Context, addr, dir string, b hub.Backend, ready func(LANInfo), opts ...LANOption) error {
	var o lanOptions
	for _, opt := range opts {
		opt(&o)
	}
	token, err := LANToken(dir)
	if err != nil {
		return fmt.Errorf("hub lan token: %w", err)
	}
	lanTok := newLiveToken(filepath.Join(dir, LANTokenName), token, o.logf)
	agentTok, agentFile := func() string { return "" }, ""
	if o.agent {
		agent, err := AgentToken(dir)
		if err != nil {
			return fmt.Errorf("hub agent token: %w", err)
		}
		agentFile = filepath.Join(dir, AgentTokenName)
		agentTok = newLiveToken(agentFile, agent, o.logf).get
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("hub lan %q: %w", addr, err)
	}
	if ready != nil {
		ready(LANInfo{URLs: lanURLs(l.Addr()), TokenFile: filepath.Join(dir, LANTokenName), AgentTokenFile: agentFile})
	}
	return Serve(ctx, l, b, serveOpts(withCheck(lanCheckLive(lanTok.get, agentTok, o.logf)), o.serve)...)
}

// lanURLs are the URLs other machines can use for a listener: the
// machine's .local name, then each private IPv4 address it listens on.
func lanURLs(a net.Addr) []string {
	ta, ok := a.(*net.TCPAddr)
	if !ok {
		return nil
	}
	port := fmt.Sprint(ta.Port)
	var urls []string
	if host, err := os.Hostname(); err == nil && host != "" {
		if !strings.Contains(host, ".") {
			host += ".local"
		}
		urls = append(urls, "http://"+net.JoinHostPort(host, port))
	}
	var ips []net.IP
	if ta.IP.IsUnspecified() {
		addrs, _ := net.InterfaceAddrs()
		for _, ia := range addrs {
			if n, ok := ia.(*net.IPNet); ok {
				ips = append(ips, n.IP)
			}
		}
	} else {
		ips = []net.IP{ta.IP}
	}
	for _, ip := range ips {
		if ip4 := ip.To4(); ip4 != nil && !ip4.IsLoopback() && privatePeer(net.JoinHostPort(ip4.String(), "1")) {
			urls = append(urls, "http://"+net.JoinHostPort(ip4.String(), port))
		}
	}
	return urls
}

// liveToken is a token file reread when it changes, so writing a new
// token there (rotating it) applies without a hub restart. A file gone
// or emptied keeps the last token: a slip must not lock you out, nor
// let anyone in.
type liveToken struct {
	path string
	logf func(string, ...any)

	mu    sync.Mutex
	mod   time.Time
	size  int64
	token string
}

func newLiveToken(path, token string, logf func(string, ...any)) *liveToken {
	t := &liveToken{path: path, logf: logf, token: token}
	if fi, err := os.Stat(path); err == nil {
		t.mod, t.size = fi.ModTime(), fi.Size()
	}
	return t
}

// get returns the token, reading the file again when it changed.
func (t *liveToken) get() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	fi, err := os.Stat(t.path)
	if err != nil || (fi.ModTime().Equal(t.mod) && fi.Size() == t.size) {
		return t.token
	}
	t.mod, t.size = fi.ModTime(), fi.Size()
	b, err := os.ReadFile(t.path)
	if err != nil {
		return t.token
	}
	if s := strings.TrimSpace(string(b)); s != "" && s != t.token {
		t.token = s
		if t.logf != nil {
			t.logf("hub: %s changed; the new token applies now", filepath.Base(t.path))
		}
	}
	return t.token
}
