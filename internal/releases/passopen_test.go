package releases

import (
	"context"
	"errors"
	"testing"
	"time"
)

// waitingPath is the read of gateRepo's runs waiting on a review.
const waitingPath = "repos/acme/tool/actions/runs?status=waiting&per_page=30"

// TestWatcher_PassOpen: a pass approves what the gate allows in each repo
// with an open cut, and leaves the rest of the last read as it was.
func TestWatcher_PassOpen(t *testing.T) {
	stale := []Waiting{{Repo: gateRepo, RunID: gateRun, Reason: "stale"}}
	cases := []struct {
		name        string
		gated       bool
		readErr     error
		repos       []Repo
		wantWaiting map[string]int // repo: runs still waiting after the pass
		wantReason  string         // gateRepo's first waiting run's reason, when one waits
		wantReviews int
		wantReads   int // reads of gateRepo's waiting runs
	}{
		{"approves the open cut's run", true, nil,
			[]Repo{{Repo: "acme/other"}, {Repo: gateRepo, Environments: []string{"release"}, Waiting: stale}},
			map[string]int{"acme/other": 0, gateRepo: 0}, "", 1, 1},
		{"keeps what waits when the read fails", true, errors.New("HTTP 502"),
			[]Repo{{Repo: "acme/other"}, {Repo: gateRepo, Environments: []string{"release"}, Waiting: stale}},
			map[string]int{"acme/other": 0, gateRepo: 1}, "stale", 0, 1},
		{"skips a repo the last read didn't list", true, nil,
			[]Repo{{Repo: "acme/other"}},
			map[string]int{"acme/other": 0}, "", 0, 0},
		{"does nothing without a gate", false, nil,
			[]Repo{{Repo: gateRepo, Waiting: stale}},
			map[string]int{gateRepo: 1}, "stale", 0, 0},
	}
	for _, c := range cases {
		f := waitingRepo()
		if c.readErr != nil {
			f.errs = map[string]error{waitingPath: c.readErr}
		}
		opts := Options{Manifest: "acme/ship", API: f, Now: func() time.Time { return gateNow }}
		if c.gated {
			opts.Gate = newTestGate(t, f, gateCut())
		}
		w := New(opts)
		w.snap.Repos = c.repos
		t.Run(c.name, func(t *testing.T) {
			w.PassOpen(t.Context())

			if len(w.snap.Repos) != len(c.wantWaiting) {
				t.Fatalf("repos after the pass = %+v, want %d", w.snap.Repos, len(c.wantWaiting))
			}
			for _, r := range w.snap.Repos {
				if n, ok := c.wantWaiting[r.Repo]; !ok || len(r.Waiting) != n {
					t.Errorf("%s waits on %d runs (%+v), want %d", r.Repo, len(r.Waiting), r.Waiting, n)
				}
				if r.Repo == gateRepo && len(r.Waiting) > 0 && r.Waiting[0].Reason != c.wantReason {
					t.Errorf("%s's run waits because %q, want %q", r.Repo, r.Waiting[0].Reason, c.wantReason)
				}
			}
			if len(f.reviews) != c.wantReviews {
				t.Errorf("reviews = %q, want %d", f.reviews, c.wantReviews)
			}
			if n := f.calls[waitingPath]; n != c.wantReads {
				t.Errorf("read %s's waiting runs %d times, want %d", gateRepo, n, c.wantReads)
			}
			if n := f.calls["repos/acme/other/actions/runs?status=waiting&per_page=30"]; n != 0 {
				t.Errorf("read a repo with no open cut %d times", n)
			}
		})
	}
}

// signalReviewer is a fakeReviewer that says on reviewed when it reviews.
type signalReviewer struct {
	*fakeReviewer
	reviewed chan struct{}
}

func (f *signalReviewer) ReviewDeployments(ctx context.Context, repo string, runID int64, ids []int64, approve bool, comment string) error {
	err := f.fakeReviewer.ReviewDeployments(ctx, repo, runID, ids, approve, comment)
	select {
	case f.reviewed <- struct{}{}:
	default:
	}
	return err
}

func TestWatcherWatchCuts_PassesOnEachTickUntilCancelled(t *testing.T) {
	f := waitingRepo()
	sig := &signalReviewer{fakeReviewer: f, reviewed: make(chan struct{}, 1)}
	store := &CutStore{}
	if err := store.Add(gateCut(), gateNow); err != nil {
		t.Fatal(err)
	}
	gate := NewGate(GateOptions{Cuts: store, API: sig, Now: func() time.Time { return gateNow }})
	w := New(Options{Manifest: "acme/ship", API: f, Now: func() time.Time { return gateNow }, Gate: gate, GateEvery: time.Millisecond})
	w.snap.Repos = []Repo{{Repo: gateRepo, Environments: []string{"release"}}}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		w.watchCuts(ctx)
		close(done)
	}()

	select {
	case <-sig.reviewed:
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("no tick ran the gate")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("watchCuts didn't return once its context ended")
	}
	// The fake still lists the run as waiting, so later ticks find it
	// again: the gate mustn't approve the same attempt twice.
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.reviews) != 1 {
		t.Errorf("reviews = %q, want the run approved once however many ticks ran", f.reviews)
	}
}

func TestDispatchInputs(t *testing.T) {
	cases := []struct {
		name, nonce string
		declares    bool
		wantNonce   string // "*": any 16 hex digits
		wantFields  int
	}{
		{"no nonce input", "abc", false, "", 2},
		{"the given nonce", gateNonce, true, gateNonce, 3},
		{"a random nonce", "", true, "*", 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := &Plan{Tag: "v1.3.0", NonceInput: c.declares}
			fields, nonce, err := dispatchInputs(p, "main", c.nonce)
			if err != nil {
				t.Fatal(err)
			}
			if c.wantNonce == "*" {
				if len(nonce) != 16 {
					t.Errorf("nonce = %q, want 16 hex digits", nonce)
				}
			} else if nonce != c.wantNonce {
				t.Errorf("nonce = %q, want %q", nonce, c.wantNonce)
			}
			if len(fields) != c.wantFields || fields["ref"] != "main" || fields["inputs[tag]"] != "v1.3.0" {
				t.Errorf("fields = %v", fields)
			}
			if c.declares && fields["inputs["+NonceInput+"]"] != nonce {
				t.Errorf("fields send nonce %q, want %q", fields["inputs["+NonceInput+"]"], nonce)
			}
		})
	}
}
