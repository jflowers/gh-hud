package releases

// The CI gate: the check runs on a commit, and the macOS job GitHub
// cancelled before any runner took it.

import (
	"context"
	"strings"

	"github.com/jflowers/gh-hud/internal/ciruns"
	"golang.org/x/sync/errgroup"
)

// ciCheck says whether the release workflow's preflight would take sha's
// CI, the way ship's `gh ship release` judges it (not_releasable).
//
// With required (the caller's ci_checks), it judges only those check
// runs: each must have concluded success, which is exactly what ship's
// preflight checks; other check runs, finished or not, don't count.
//
// Without, every check run on sha must have finished and none failed,
// timed out or been cancelled, except a macOS job GitHub cancelled before
// any runner took it (hosted macOS capacity ran short; it never ran). A
// run still queued or going fails it, and so does a commit with no check
// runs at all: a release can't be undone, so CI that hasn't spoken yet is
// never read as green.
//
// A failed check's Detail is "<short sha>: <why>".
func ciCheck(ctx context.Context, api API, repo, sha string, required []string) (Check, error) {
	runs, err := ciruns.Fetch(ctx, api, repo, sha)
	if err != nil {
		return Check{}, err
	}
	short := shortSHA(sha)
	if len(required) > 0 {
		return requiredCheck(runs, short, required), nil
	}
	if len(runs) == 0 {
		return Check{Name: CheckCI, Detail: short + ": no check runs"}, nil
	}
	var failed, running, skipped []string
	var cancelled []ciruns.Run
	for _, r := range runs {
		if r.Unfinished() {
			running = append(running, r.Name)
			continue
		}
		switch r.Conclusion {
		case "failure", "timed_out":
			failed = append(failed, r.Name)
		case "cancelled":
			cancelled = append(cancelled, r)
		}
	}
	// Cancelled jobs resolve four at a time: a commit can carry many, and
	// the first error cancels the rest.
	if len(cancelled) > 0 {
		// N = 4: GitHub's secondary-rate-limit guidance favors small
		// concurrent bursts; 4 bounds the per-commit burst while
		// covering the common 3-cancelled-jobs case with headroom (p95
		// latency is dominated by the slowest single call, not the sum).
		// Follow-up (deferred design D5): a single GraphQL query would
		// collapse the whole per-commit call model; the issue is filed
		// post-merge under release-walkback-observability.
		g, gctx := errgroup.WithContext(ctx)
		g.SetLimit(4)
		unacquired := make([]bool, len(cancelled))
		for i, r := range cancelled {
			g.Go(func() error {
				u, err := ciruns.UnacquiredMacOS(gctx, api, repo, r.ID)
				if err != nil {
					return err
				}
				unacquired[i] = u
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			return Check{}, err
		}
		for i, r := range cancelled {
			if unacquired[i] {
				skipped = append(skipped, r.Name)
			} else {
				failed = append(failed, r.Name)
			}
		}
	}
	var bad []string
	if len(failed) > 0 {
		bad = append(bad, "check runs failed: "+strings.Join(failed, ", "))
	}
	if len(running) > 0 {
		bad = append(bad, "check runs not finished: "+strings.Join(running, ", "))
	}
	if len(bad) > 0 {
		return Check{Name: CheckCI, Detail: short + ": " + strings.Join(bad, "; ")}, nil
	}
	detail := "every check passed on " + short
	if len(skipped) > 0 {
		detail += " (never got a macOS runner: " + strings.Join(skipped, ", ") + ")"
	}
	return Check{Name: CheckCI, OK: true, Detail: detail}, nil
}

// requiredCheck judges runs by the ci_checks names alone: each one's
// first run (GitHub lists the newest first) must have concluded success.
// A name with no run is "not run"; one still going names its status. One
// GitHub says completed but gives no conclusion is "completed with no
// conclusion": GitHub has produced such runs, and a bare "completed" reads
// as a pass.
func requiredCheck(runs []ciruns.Run, short string, required []string) Check {
	var bad []string
	for _, name := range required {
		state := "not run"
		for _, r := range runs {
			if r.Name != name {
				continue
			}
			state = r.State()
			break
		}
		if state != "success" {
			bad = append(bad, name+" "+state)
		}
	}
	if len(bad) > 0 {
		return Check{Name: CheckCI, Detail: short + ": ci_checks not passed: " + strings.Join(bad, ", ")}
	}
	return Check{Name: CheckCI, OK: true, Detail: "ci_checks passed on " + short + ": " + strings.Join(required, ", ")}
}

// shortSHA is a commit's first seven characters.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
