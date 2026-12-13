package hub

import "context"

// The hub has one owner, and its trust boundary is how it knows a call
// is theirs: the socket sits in a 0700 directory, the tokens live in
// 0600 files the owner alone can read, and the tailnet listener answers
// only the hub's own tailnet user. These are the verdicts the boundary
// hands the handler (FR-018): who made this call.

const (
	// CallerOwner is the single owner the boundary authenticated: the
	// holder of the hub token, the LAN token, a device logged in as the
	// hub's own tailnet user, or whoever's inside the socket's 0700
	// directory. Case actions run as this caller alone (FR-018).
	CallerOwner = "owner"

	// CallerAgent is the agent token's caller: the herdr agent reading
	// the hub to shadow your work. It acts for no one — the actions it
	// may call at all are listed in agentCalls, and a case action is
	// never among them: the agent that proposed an action can never be
	// the one to run it (FR-009).
	CallerAgent = "agent"

	// CallerLocal is the hub's own process — the TUI embedded in
	// gh-hud, a test. No boundary check runs for this caller because
	// there is no boundary between the hub and itself; whoever runs
	// the hub is its owner.
	CallerLocal = "local"
)

// callerKey carries the caller a listener's check vouched for, so what
// the handler gates on (server.go, FR-018) and what the audit lines
// name (ExecuteCaseAction) are one and the same verdict.
type callerKey struct{}

// WithCaller returns ctx carrying who the trust boundary vouched for.
// Only a listener's check calls this — a check that ran and said yes.
func WithCaller(ctx context.Context, who string) context.Context {
	return context.WithValue(ctx, callerKey{}, who)
}

// Caller is who the trust boundary vouched for on this call, or "" when
// no listener stamped one. The empty verdict means just that — no
// verdict — never a default caller: the case-action handlers read it to
// decide, so an unstamped call fails closed rather than passing as
// someone it wasn't proven to be.
func Caller(ctx context.Context) string {
	who, _ := ctx.Value(callerKey{}).(string)
	return who
}
