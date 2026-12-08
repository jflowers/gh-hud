package dispatch

// The checkout actions (checkout_actions.go) on a stealth overlay's own
// Workspaces row (CheckoutHealth.Overlay): an overlay is a repo of its own
// at <ghws root>/<workspace>/.uf/<name>, shared by every checkout of the
// workspace that links into it, with origin (the overlay's private repo)
// as the remote it syncs from and opens PRs on. So:
//
//   - pull: upkeep's overlay sync (overlaysScript) on this overlay alone:
//     restore Dewey's cache churn and fast-forward, never pushing;
//   - upkeep: pull, then its learnings PR when it's clean on its default
//     branch;
//   - learnings: commit its untracked learnings on the day's branch and
//     open the PR (overlayLearningsPRScript, as after a run);
//   - discard: discardScript, as on a checkout;
//   - save: commit its leftover work (uncommitted files but learnings and
//     Dewey's cache, commits no remote has) on a wip branch built off its
//     HEAD in a scratch index, push it to origin, open a draft PR into the
//     default branch, then put the overlay back on its default branch at
//     the remote's tip;
//   - reindex: none (the checkouts' vaults are reindexed on their rows).
//
// Each refuses an overlay a checkout with a live run (or a dispatch)
// links to, as the overlay sync leaves it; pull and upkeep say so as
// what they left.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// errOverlayInUse is why an action doesn't touch an overlay a run uses.
var errOverlayInUse = errors.New("in use by a run")

// overlayAction runs a on the overlay at rel under m's ghws root (dir is
// its Dir) with the slot held, and returns its outcome line.
func (d *Dispatcher) overlayAction(ctx context.Context, m Machine, dir, rel string, a CheckoutAction) (string, error) {
	switch a {
	case CheckoutPull, CheckoutUpkeep:
		u, err := d.overlaySync(ctx, m, dir, rel)
		if err == nil && a == CheckoutUpkeep && len(u.Left) == 0 {
			lines, lerr := d.overlayLearnings(ctx, m, dir)
			u.Did = append(u.Did, lines...)
			if lerr != nil {
				u.Err = "learnings PR: " + lerr.Error()
			}
		}
		if u.At.IsZero() {
			return "not started: " + err.Error(), err
		}
		d.recordUpkeep(m.key(), dir, u)
		if u.Err != "" {
			return u.String(), errors.New(u.Err)
		}
		return u.String(), nil
	case CheckoutLearnings:
		if !d.o().LearningsPR {
			return "not started: learnings_pr is off", errors.New("learnings_pr is off")
		}
		if err := d.overlayIdle(ctx, m, dir, rel); err != nil {
			return "not started: " + err.Error(), err
		}
		u := UpkeepResult{At: time.Now()}
		lines, err := d.overlayLearnings(ctx, m, dir)
		u.Did = lines
		if err != nil {
			u.Err = err.Error()
		} else if len(lines) == 0 {
			return "no learnings PR opened (none, or the day's PR is still open)", nil
		}
		d.recordUpkeep(m.key(), dir, u)
		if u.Err != "" {
			return u.String(), errors.New(u.Err)
		}
		return u.String(), nil
	case CheckoutDiscard:
		return d.overlayDiscard(ctx, m, dir, rel)
	case CheckoutSave:
		return d.overlaySave(ctx, m, dir, rel)
	case CheckoutReindex:
		err := errors.New("an overlay has no Dewey index of its own: reindex a checkout that links to it")
		return "not started: " + err.Error(), err
	}
	return "", fmt.Errorf("unknown checkout action %q", a)
}

// overlaySync fast-forwards the one overlay (overlaysScript with only).
// u.At is zero when it didn't run.
func (d *Dispatcher) overlaySync(ctx context.Context, m Machine, dir, rel string) (UpkeepResult, error) {
	out, err := m.shell(ctx, overlaysScript(m.GhwsRoot, d.busyDirs(ctx, m, dir), false, rel))
	all, each := parseOverlays(out, false)
	if all.Err != "" {
		return UpkeepResult{}, errors.New(all.Err)
	}
	u, ok := each[rel]
	if !ok {
		if err == nil {
			err = errors.New("not an overlay (no git repo of its own there)")
		}
		return UpkeepResult{}, err
	}
	u.At = time.Now()
	if err != nil {
		u.Err = err.Error()
	}
	return u, nil
}

// overlayLearnings opens the overlay's learnings PR and returns its line.
func (d *Dispatcher) overlayLearnings(ctx context.Context, m Machine, dir string) ([]string, error) {
	if !d.o().LearningsPR {
		return nil, nil
	}
	ws, _, _ := strings.Cut(strings.TrimPrefix(dir, strings.TrimRight(m.GhwsRoot, "/")+"/"), "/")
	return d.overlayLearningsPRsIn(ctx, m, Record{Machine: m.key(), Dir: dir, Workspace: ws}, true)
}

// overlayIdle fails when a checkout with a run (or a dispatch) in it
// links to the overlay, or it isn't one.
func (d *Dispatcher) overlayIdle(ctx context.Context, m Machine, dir, rel string) error {
	busy := d.busyDirs(ctx, m, dir)
	out, err := m.shell(ctx, overlaysReadScript(m.GhwsRoot, busy))
	if err != nil {
		return err
	}
	rows := parseWorkspaces(out)
	h, ok := rows[rel]
	if !ok || !h.Overlay {
		return errors.New("not an overlay (no git repo of its own there)")
	}
	if len(h.inUse) > 0 {
		return errOverlayInUse
	}
	return nil
}

// overlayDiscard throws the overlay's uncommitted changes away
// (discardScript) and records it as its last upkeep.
func (d *Dispatcher) overlayDiscard(ctx context.Context, m Machine, dir, rel string) (string, error) {
	if err := d.overlayIdle(ctx, m, dir, rel); err != nil {
		return "not started: " + err.Error(), err
	}
	out, err := m.shell(ctx, "cd -- "+shellQuoteTilde(dir)+" || exit 1\n"+
		"git status --porcelain --untracked-files=all | "+churnGrep+" | grep -c . || :\n")
	if err != nil {
		return "not started: " + err.Error(), err
	}
	n, _ := strconv.Atoi(strings.TrimSpace(out))
	if n == 0 {
		return "nothing to discard", nil
	}
	u := UpkeepResult{At: time.Now()}
	if _, err := m.shell(ctx, discardScript(dir)); err != nil {
		u.Err = "discard: " + err.Error()
	} else {
		u.Did = append(u.Did, fmt.Sprintf("discard %d uncommitted file(s)", n))
		ws, _, _ := strings.Cut(rel, "/.uf/")
		d.clearOverlayWork(m.key(), ws)
	}
	d.recordUpkeep(m.key(), dir, u)
	if u.Err != "" {
		return u.String(), errors.New(u.Err)
	}
	return u.String(), nil
}

// overlaySave puts the overlay's leftover work on a wip branch of origin
// with a draft PR (overlaySaveScript) and records it as its last upkeep.
func (d *Dispatcher) overlaySave(ctx context.Context, m Machine, dir, rel string) (string, error) {
	if err := d.overlayIdle(ctx, m, dir, rel); err != nil {
		return "not started: " + err.Error(), err
	}
	ws, name, _ := strings.Cut(rel, "/.uf/")
	where := ws + "/.uf/" + name
	if m.key() != "" {
		where = m.key() + ":" + where
	}
	now := time.Now()
	label := ws
	if _, l, ok := strings.Cut(ws, "@"); ok && l != "" {
		label = l
	}
	wip := fmt.Sprintf("wip/%s/%s-saved-%s", sanitize(label), sanitize(name), now.UTC().Format("20060102T150405"))
	title := "wip: work saved from " + ws + "/.uf/" + name
	body := fmt.Sprintf("Saved by hand from gh-hud's Workspaces list: the work left in the stealth overlay `%s`.\n\n"+
		"Opened as a draft by gh-hud. The overlay is back on its default branch.\n", where)
	u, nothing := d.saveOverlayWork(ctx, m, dir, wip, title, body, now)
	if nothing {
		return "nothing to save", nil
	}
	if u.Err == "" {
		d.clearOverlayWork(m.key(), ws)
	}
	d.recordUpkeep(m.key(), dir, u)
	if u.Err != "" {
		return u.String(), errors.New(u.Err)
	}
	return u.String(), nil
}

// saveOverlayWork runs overlaySaveScript in the overlay at dir and reads
// what it did into an upkeep result at now; nothing reports that there
// was no work to save.
func (d *Dispatcher) saveOverlayWork(ctx context.Context, m Machine, dir, wip, title, body string, now time.Time) (u UpkeepResult, nothing bool) {
	out, err := m.shell(ctx, overlaySaveScript(dir, wip, title, body))
	u = UpkeepResult{At: now}
	saved := false
	for _, line := range nonEmptyLines(out) {
		f := strings.Split(line, "\t")
		switch {
		case f[0] == "none":
			return UpkeepResult{}, true
		case f[0] == "pushed" && len(f) == 2:
			saved = true
			u.Did = append(u.Did, "push the work to origin/"+f[1])
		case f[0] == "pr" && len(f) == 2:
			u.Did = append(u.Did, "draft PR "+f[1])
		case f[0] == "back" && len(f) == 2:
			u.Did = append(u.Did, "put the overlay back on "+f[1])
		case f[0] == "left" && len(f) == 2:
			u.Left = append(u.Left, f[1])
		}
	}
	if err != nil {
		u.Err = "save: " + err.Error()
		if saved {
			u.Err += " (the work is on origin/" + wip + ")"
		}
	}
	return u, false
}

// overlaySaveScript commits the overlay in dir's leftover work on top of
// its HEAD in a scratch index (the working tree, index and branch stay as
// they are until the push succeeded), pushes it to origin as branch, and
// opens a draft PR on the remote it syncs from (ov_remote) into its
// default branch. Then it throws the saved work away and puts the overlay
// on its default branch at the remote's tip. Untracked learnings, Dewey's
// cache and ignored files are neither saved nor touched. It prints "none"
// when there's nothing to save, else "pushed<TAB>branch",
// "pr<TAB>url", "back<TAB>default" and "left<TAB>what" lines; it fails
// (exit 1, why on stderr) before anything changed but the push.
func overlaySaveScript(dir, branch, title, body string) string {
	q := shellQuote
	return "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
		overlayRemoteFn +
		"ov_remote || { echo 'no remote to sync from' >&2; exit 1; }\n" +
		"[ -n \"$def\" ] || { echo \"no default branch on $r\" >&2; exit 1; }\n" +
		"git fetch -q \"$r\" || { echo \"fetch $r failed\" >&2; exit 1; }\n" +
		"n=$(git status --porcelain --untracked-files=all | " + churnGrep + " | grep -c .)\n" +
		"unp=$(git rev-list --count HEAD --not --remotes)\n" +
		"[ \"$n\" -gt 0 ] || [ \"$unp\" -gt 0 ] || { echo none; exit 0; }\n" +
		"tmp=$(mktemp -d) || exit 1\n" +
		"trap 'rm -rf \"$tmp\"' EXIT\n" +
		"c=$(git rev-parse HEAD) || exit 1\n" +
		"if [ \"$n\" -gt 0 ]; then\n" +
		"  idx=$(git rev-parse --git-path index)\n" +
		"  [ ! -f \"$idx\" ] || cp \"$idx\" \"$tmp/index\"\n" +
		"  c=$(export GIT_INDEX_FILE=\"$tmp/index\" && git add -A -- . " +
		q(":(exclude)"+learningsDir) + " " + q(":(exclude)"+deweyCacheDir) + " " + q(":(exclude)"+reindexPidPath) +
		" && t=$(git write-tree) && git commit-tree \"$t\" -p HEAD -m " + q(title) + ") || { echo 'commit failed' >&2; exit 1; }\n" +
		"fi\n" +
		"git push -q origin \"$c:refs/heads/\"" + q(branch) + " || { echo 'push to origin failed' >&2; exit 1; }\n" +
		"printf 'pushed\\t%s\\n' " + q(branch) + "\n" +
		"repo=$(git remote get-url \"$r\" | sed -E 's#\\.git$##; s#^.*[:/]([^/]+/[^/]+)$#\\1#')\n" +
		"owner=$(git remote get-url origin | sed -E 's#\\.git$##; s#^.*[:/]([^/]+)/[^/]+$#\\1#')\n" +
		"if url=$(gh pr create --draft --repo \"$repo\" --base \"$def\" --head \"$owner\":" + q(branch) +
		" --title " + q(title) + " --body " + q(body) + "); then printf 'pr\\t%s\\n' \"$url\"\n" +
		"else printf 'left\\tno draft PR: gh pr create failed\\n'; fi\n" +
		"git reset -q --hard HEAD\n" +
		"git clean -q -f -d -e " + q("/"+learningsDir) + " -e " + q("/"+deweyCacheDir) + " -e " + q("/"+reindexPidPath) + "\n" +
		"cur=$(git branch --show-current)\n" +
		"if [ \"$cur\" != \"$def\" ]; then\n" +
		"  if git rev-parse -q --verify \"refs/heads/$def\" >/dev/null; then git switch -q \"$def\"\n" +
		"  else git switch -q -c \"$def\" --track \"$r/$def\"; fi || { printf 'left\\tstill on %s: switch to %s failed\\n' \"${cur:-a detached HEAD}\" \"$def\"; exit 0; }\n" +
		"fi\n" +
		"if [ \"$(git rev-list --count \"$r/$def..HEAD\")\" -gt 0 ] && [ \"$(git rev-list --count HEAD --not --remotes)\" -gt 0 ] && " +
		"[ \"$(git rev-list --count \"$c..HEAD\")\" -gt 0 ]; then\n" +
		"  printf 'left\\t%s has commits that were not saved\\n' \"$def\"; exit 0\n" +
		"fi\n" +
		"git reset -q --hard \"$r/$def\"\n" +
		"printf 'back\\t%s\\n' \"$def\"\n"
}
