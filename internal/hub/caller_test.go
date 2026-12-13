package hub

import (
	"context"
	"testing"
)

// TestCaller_IsUnknownWhenNoBoundaryVouched covers the verdict the
// case-action gate fails closed on: a context no listener stamped.
func TestCaller_IsUnknownWhenNoBoundaryVouched(t *testing.T) {
	if got := Caller(t.Context()); got != "" {
		t.Errorf("Caller of an unstamped context = %q, want %q", got, "")
	}
}

// TestCaller_IsWhoTheBoundaryVouched covers the round trip: each
// verdict the boundary can stamp reads back exactly, and a stamped
// context is its own — one call's verdict never leaks to another.
func TestCaller_IsWhoTheBoundaryVouched(t *testing.T) {
	for _, who := range []string{CallerOwner, CallerAgent, CallerLocal} {
		if got := Caller(WithCaller(context.Background(), who)); got != who {
			t.Errorf("Caller(WithCaller(%q)) = %q, want %q", who, got, who)
		}
	}
	plain := context.Background()
	_ = WithCaller(plain, CallerOwner)
	if got := Caller(plain); got != "" {
		t.Errorf("stamping a derived context changed the base one: Caller = %q", got)
	}
}
