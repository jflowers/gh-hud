package dispatch

// Upkeep's backups of an overlay's leftover work. A run can leave work in
// a stealth overlay (<workspace>/.uf/<name>) as well as in its checkout:
// the uf pipeline writes its openspec change there, and on 2026-12-07 an
// issue run left five such files in mini2's
// fullsend-ai@enceladus/.uf/fullsend. The overlay sync leaves an overlay
// with work in it alone, and every dispatch into a checkout of the
// workspace refuses to start, so until someone saved or discarded it by
// hand the workspace took no work.
//
// Now the overlay sweep (syncAllOverlays), with [upkeep] mode = "auto",
// saves that work as the overlay's "save" action does (overlaySaveScript):
// committed on wip/<label>/<name>-<task>-<num>-<started> of the overlay's
// origin, with a draft PR into its default branch, and the overlay put
// back on its default branch at the remote's tip. Only work a finished
// gh-hud run left (its record says so: an "overlay .uf/<name>:" line in
// Left) and only once the run no longer waits for a retry: a run that
// also left work in its checkout waits as the checkout's backup does
// (leftoversDue), since a retry resumes there; a run that left work only
// in the overlay doesn't wait, since a retry can't resume it (resumes
// reads the checkout). "report" says what it would save. Untracked
// learnings and Dewey's cache stay, as with every save.

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// overlayWorkLeft reports whether an overlaysScript "left" reason is work
// in the overlay (rather than a branch, upstream or fetch problem).
func overlayWorkLeft(why string) bool {
	return strings.HasSuffix(why, " uncommitted") || strings.HasSuffix(why, " unpushed commit(s)")
}

// overlayLeftBy is the finished run that left the work in workspace's
// overlay name on m: the newest finished run in a checkout of the
// workspace, when its leftovers name the overlay. A later run that left
// the overlay as it found it would have listed the work too, so a newest
// run that doesn't means the work isn't a run's.
func (d *Dispatcher) overlayLeftBy(m Machine, workspace, name string) (Record, bool) {
	recs := d.snapshot()
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		if r.Machine != m.key() || r.Workspace != workspace || !finished(r) {
			continue
		}
		if slices.ContainsFunc(r.Left, func(l string) bool { return strings.HasPrefix(l, overlayLeftPrefix(name)) }) {
			return r, true
		}
		return Record{}, false
	}
	return Record{}, false
}

// overlayLeftPrefix starts a run's Left line about overlay name.
func overlayLeftPrefix(name string) string {
	return "overlay .uf/" + name + ":"
}

// leftCheckoutWork reports whether r left work in its checkout too, not
// only in overlays.
func leftCheckoutWork(r Record) bool {
	return slices.ContainsFunc(r.Left, func(l string) bool { return !strings.HasPrefix(l, "overlay .uf/") })
}

// overlayWip names an overlay backup's branch, title and draft PR body.
func overlayWip(m Machine, workspace, name string, r Record) (branch, title, body string) {
	label := workspace
	if _, l, ok := strings.Cut(workspace, "@"); ok && l != "" {
		label = l
	}
	branch = fmt.Sprintf("wip/%s/%s-%s-%d-%s", sanitize(label), sanitize(name), r.Task, r.Num, r.StartedAt.UTC().Format("20060102T1504"))
	title = fmt.Sprintf("wip: what %s %s left in .uf/%s (gh-hud upkeep)", r.Task, r.Ref, name)
	where := workspace + "/.uf/" + name
	if m.key() != "" {
		where = m.key() + ":" + where
	}
	var b strings.Builder
	fmt.Fprintf(&b, "The %s run of %s started %s and left this work in the stealth overlay `%s`. "+
		"While it was there, no dispatch could start in a checkout of the workspace, so gh-hud's upkeep saved it here "+
		"and put the overlay back on its default branch.\n\n", r.Task, r.Ref, r.StartedAt.UTC().Format(time.RFC3339), where)
	b.WriteString("Merge it if the overlay should keep it; close it otherwise.\n")
	var left []string
	for _, l := range r.Left {
		if strings.HasPrefix(l, overlayLeftPrefix(name)) {
			left = append(left, "- "+oneLine(l))
		}
	}
	if len(left) > 0 {
		b.WriteString("\nLeft:\n" + strings.Join(left, "\n") + "\n")
	}
	return branch, title, b.String()
}

// backUpOverlays saves the work the overlay sweep left in each overlay
// (each, keyed by path under m's ghws root) when a finished run left it
// and it no longer waits for a retry, and folds what it did into each
// overlay's result and the pass's (u).
func (d *Dispatcher) backUpOverlays(ctx context.Context, m Machine, u *UpkeepResult, each map[string]UpkeepResult, report bool) {
	rels := make([]string, 0, len(each))
	for rel := range each {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		o := each[rel]
		i := slices.IndexFunc(o.Left, overlayWorkLeft)
		if i < 0 {
			continue
		}
		ws, name, ok := strings.Cut(rel, "/.uf/")
		if !ok {
			continue
		}
		run, ok := d.overlayLeftBy(m, ws, name)
		if !ok {
			o.Left = append(o.Left, "work no gh-hud run left: not backed up")
			each[rel] = o
			continue
		}
		if leftCheckoutWork(run) {
			if due, wait := d.leftoversDue(ctx, run, time.Now()); !due {
				o.Left = append(o.Left, fmt.Sprintf("%s's work waits for a retry %s", run.Ref, wait))
				each[rel] = o
				continue
			}
		}
		wip, title, body := overlayWip(m, ws, name, run)
		if report {
			o.Did = append(o.Did, "save "+run.Ref+"'s work to origin/"+wip+" with a draft PR")
			u.Did = append(u.Did, "save "+rel+"'s work to origin/"+wip+" with a draft PR")
			each[rel] = o
			continue
		}
		s, nothing := d.saveOverlayWork(ctx, m, overlayDir(m.GhwsRoot, rel), wip, title, body, time.Now())
		if nothing {
			continue
		}
		if s.Err != "" {
			o.Left = append(o.Left, s.Err)
			u.Left = append(u.Left, rel+": "+s.Err)
			each[rel] = o
			continue
		}
		why := o.Left[i]
		o.Left = slices.Delete(o.Left, i, i+1)
		u.Left = slices.DeleteFunc(u.Left, func(l string) bool { return l == rel+": "+why })
		o.Did = append(o.Did, s.Did...)
		o.Left = append(o.Left, s.Left...)
		u.Did = append(u.Did, "save "+rel+"'s work ("+run.Ref+") to origin/"+wip)
		for _, l := range s.Left {
			u.Left = append(u.Left, rel+": "+l)
		}
		each[rel] = o
		d.clearOverlayWork(m.key(), ws)
	}
}
