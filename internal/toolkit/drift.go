package toolkit

// Scaffold drift (issue #77): a dry run of each target's inits at the
// fleet's pins, in a scratch worktree, says whether the repo still holds
// what those releases write. A difference is a hand edit to a tool-owned
// file, or a rollout the repo missed; a user-owned file that differs from
// the release is one the init skips, so it never gets updates.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// DriftStatus is a target's drift outcome.
type DriftStatus string

const (
	DriftNone    DriftStatus = "matches the pin"
	DriftFound   DriftStatus = "drifted"
	DriftAhead   DriftStatus = "ahead of the pin" // scaffolded from a newer release; not drift
	DriftRolling DriftStatus = "rolling out"      // a rollout covers it; checked after
	DriftFailed  DriftStatus = "failed"
)

// Drift is one target's scaffold measured against the fleet's pins.
type Drift struct {
	Target string      `json:"target"`
	Status DriftStatus `json:"status"`
	Detail string      `json:"detail,omitempty"` // why, in a few words
	// Behind lists tools last scaffolded here below the pin ("uf 0.21.0 <
	// 0.22.0"): the repo missed a rollout.
	Behind []string `json:"behind,omitempty"`
	// Files are tool-owned files a scaffold at the pins would change.
	Files   []string `json:"files,omitempty"`
	Added   int      `json:"added,omitempty"`
	Deleted int      `json:"deleted,omitempty"`
	Held    bool     `json:"held,omitempty"` // the change touches a hold path
	// Stale are user-owned files the inits skip that differ from what the
	// pins write (only for tools whose manifest entry sets force; for a
	// tool that also sets stale_paths, only files under those paths).
	Stale []string `json:"stale,omitempty"`
	// Accepted are stale files the target's accept_stale keeps as a
	// deliberate customization: they differ, and that's meant.
	Accepted []string  `json:"accepted,omitempty"`
	Checked  time.Time `json:"checked"`
	// staleChecked names the tools whose forced pass ran: of the tools
	// that set force, only those count as verified at the pin.
	staleChecked []string
	// Fix is the scaffold PR opened to bring it back to the pins, and
	// FixErr why that failed.
	Fix    string `json:"fix,omitempty"`
	FixErr string `json:"fix_err,omitempty"`
	Fixing bool   `json:"-"`
}

// Drifted reports whether a scaffold at the pins would change the repo:
// a tool-owned file differs, or a user-owned file the init skips differs
// from the release and the target doesn't accept that (the fix
// refreshes it).
func (d Drift) Drifted() bool {
	return d.Status == DriftFound && (len(d.Files) > 0 || len(d.Stale) > 0)
}

// Fixable reports whether FixDrift would act now.
func (d Drift) Fixable() bool { return d.Drifted() && d.Fix == "" && !d.Fixing }

// Summary says what drifted, on one line.
func (d Drift) Summary() string {
	var parts []string
	if len(d.Behind) > 0 {
		parts = append(parts, "missed a rollout: "+strings.Join(d.Behind, ", "))
	}
	if len(d.Files) > 0 {
		s := fmt.Sprintf("%d tool-owned file(s) differ (+%d −%d)", len(d.Files), d.Added, d.Deleted)
		if d.Held {
			s += ", agent commands or definitions among them"
		}
		parts = append(parts, s)
	}
	if len(d.Stale) > 0 {
		parts = append(parts, fmt.Sprintf("%d user-owned file(s) the init skips differ from the release", len(d.Stale)))
	}
	if len(parts) == 0 {
		if d.Detail != "" {
			return d.Detail
		}
		return string(d.Status)
	}
	return strings.Join(parts, "; ")
}

// Drift measures one target against runs (the pins, filtered with For).
// It writes nothing outside a scratch worktree.
func (s *Scaffolder) Drift(ctx context.Context, t Target, runs []Run) Drift {
	d := Drift{Target: t.Label()}
	fail := func(err error) Drift {
		d.Status, d.Detail = DriftFailed, err.Error()
		return d
	}
	if len(runs) == 0 {
		d.Status = DriftNone
		return d
	}
	src, base, def, err := s.locate(ctx, t)
	if err != nil {
		return fail(err)
	}
	had, err := s.recorded(ctx, t, src, base, def)
	if err != nil {
		return fail(err)
	}
	var ahead []string
	for _, r := range runs {
		if v := had[r.Tool.Name]; v != "" && Newer(v, r.Version) {
			ahead = append(ahead, fmt.Sprintf("%s at %s, pin %s", r.Tool.Name, v, r.Version))
		}
	}
	if len(ahead) > 0 {
		d.Status, d.Detail = DriftAhead, "scaffolded from newer releases than the pins: "+strings.Join(ahead, "; ")
		return d
	}
	for _, r := range runs {
		if v := had[r.Tool.Name]; v != "" && Newer(r.Version, v) {
			d.Behind = append(d.Behind, fmt.Sprintf("%s %s < %s", r.Tool.Name, v, r.Version))
		}
	}

	wt, done, err := s.scratch(ctx, src, base+"/"+def, "drift-"+t.Label())
	if err != nil {
		return fail(err)
	}
	defer done()
	w := func(args ...string) (string, error) { return s.Run.Run(ctx, wt, "git", args...) }
	staged := func() ([]string, int, int, error) {
		if _, err := w("add", "-A"); err != nil {
			return nil, 0, 0, err
		}
		out, err := w("diff", "--cached", "--numstat", "--no-renames")
		if err != nil {
			return nil, 0, 0, err
		}
		files, a, del := parseNumstat(out)
		return files, a, del, nil
	}

	if _, err := s.runInits(ctx, wt, t, runs, false); err != nil {
		return fail(err)
	}
	if d.Files, d.Added, d.Deleted, err = staged(); err != nil {
		return fail(err)
	}
	d.Held = held(d.Files, s.Manifest.HoldPaths)

	// Again with force, one tool at a time over the first run: what
	// changes now is a user-owned file the init left alone. Nothing it
	// writes is kept.
	stale, err := s.forcePass(ctx, wt, t, runs, false)
	if err != nil {
		return fail(err)
	}
	d.Stale, d.Accepted, d.staleChecked = stale.Stale, stale.Accepted, stale.Checked

	d.Status = DriftNone
	if len(d.Files) == 0 && len(d.Stale) == 0 {
		// The repo holds what the pins write: whatever its records say,
		// it missed nothing.
		d.Behind = nil
	}
	if len(d.Files) > 0 || len(d.Behind) > 0 || len(d.Stale) > 0 {
		d.Status = DriftFound
	}
	return d
}

// staleResult is what a forced pass found.
type staleResult struct {
	Stale    []string // differ, under the tool's stale paths, not accepted
	Accepted []string // differ, but the target accepts them
	Checked  []string // tools whose forced pass ran
}

// forcePass runs each tool that sets force again in wt with it, one at a
// time over what's there now, and lists the files each forced init
// changes under the tool's stale paths (any file, when it sets none),
// apart from those the target accepts. Every other change is reverted,
// so each tool starts from the same tree and a forced init never lands
// a file outside its stale paths (uf --force rewrites the review and
// model matrices, sibling-repos and the -custom packs). With keep, the
// stale files keep what the forced init wrote (the fix's refresh);
// without it, they are reverted too.
func (s *Scaffolder) forcePass(ctx context.Context, wt string, t Target, runs []Run, keep bool) (staleResult, error) {
	var res staleResult
	w := func(args ...string) (string, error) { return s.Run.Run(ctx, wt, "git", args...) }
	for _, r := range runs {
		if len(r.Tool.Force) == 0 {
			continue
		}
		// What the index holds is what the forced init is measured from.
		if _, err := w("add", "-A"); err != nil {
			return res, err
		}
		if _, err := s.runInits(ctx, wt, t, []Run{r}, true); err != nil {
			return res, err
		}
		tracked, err := w("diff", "--name-only", "--no-renames")
		if err != nil {
			return res, err
		}
		untracked, err := w("ls-files", "--others", "--exclude-standard")
		if err != nil {
			return res, err
		}
		var revertTracked, revertNew []string
		sortOut := func(files []string, revert *[]string) {
			for _, f := range files {
				stale := len(r.Tool.StalePaths) == 0 || underAny(f, r.Tool.StalePaths)
				switch {
				case stale && underAny(f, t.AcceptStale):
					res.Accepted = appendNew(res.Accepted, f)
				case stale:
					res.Stale = appendNew(res.Stale, f)
					if keep {
						continue
					}
				}
				*revert = append(*revert, f)
			}
		}
		sortOut(nonEmptyLines(tracked), &revertTracked)
		sortOut(nonEmptyLines(untracked), &revertNew)
		if len(revertTracked) > 0 {
			if _, err := w(append([]string{"checkout", "-q", "--"}, revertTracked...)...); err != nil {
				return res, err
			}
		}
		if len(revertNew) > 0 {
			if _, err := w(append([]string{"clean", "-fq", "--"}, revertNew...)...); err != nil {
				return res, err
			}
		}
		res.Checked = append(res.Checked, r.Tool.Name)
	}
	return res, nil
}

// underAny reports whether path is one of paths or under one: "a/" and
// "a" both cover "a/b".
func underAny(path string, paths []string) bool {
	for _, p := range paths {
		p = strings.TrimSuffix(p, "/")
		if p != "" && (path == p || strings.HasPrefix(path, p+"/")) {
			return true
		}
	}
	return false
}

// verifiable is runs less the tools that set force whose forced pass
// didn't run: a scaffold that changed nothing says nothing about the
// user-owned files such a tool writes, so it isn't verified at the pin.
func verifiable(runs []Run, checked []string) []Run {
	var out []Run
	for _, r := range runs {
		if len(r.Tool.Force) == 0 || slices.Contains(checked, r.Tool.Name) {
			out = append(out, r)
		}
	}
	return out
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func appendNew(list []string, s string) []string {
	if slices.Contains(list, s) {
		return list
	}
	return append(list, s)
}

// maxLogs bounds LogDir: the oldest go first.
const maxLogs = 200

// saveLog keeps one init's output in LogDir, and returns " (output:
// <path>)" for an error to name ("" when none was kept).
func (s *Scaffolder) saveLog(t Target, r Run, args []string, out string, runErr error) string {
	if s.LogDir == "" {
		return ""
	}
	if err := os.MkdirAll(s.LogDir, 0o700); err != nil {
		return ""
	}
	name := fmt.Sprintf("%s-%s-%s-%s.log", time.Now().UTC().Format("20060102T150405.000"),
		safeRef.ReplaceAllString(t.Label(), "_"), r.Tool.Name, r.Version)
	path := filepath.Join(s.LogDir, name)
	var b strings.Builder
	fmt.Fprintf(&b, "target: %s\nran: %s %s\nversion: %s\n", t.Label(), r.Path, strings.Join(args, " "), r.Version)
	if runErr != nil {
		fmt.Fprintf(&b, "error: %v\n", runErr)
	}
	b.WriteString("\n" + out)
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return ""
	}
	if entries, err := os.ReadDir(s.LogDir); err == nil && len(entries) > maxLogs {
		// Names start with the time, so they sort oldest first.
		for _, e := range entries[:len(entries)-maxLogs] {
			_ = os.Remove(filepath.Join(s.LogDir, e.Name()))
		}
	}
	return " (output: " + path + ")"
}

// runInit runs one init with Env set, when the runner can.
func (s *Scaffolder) runInit(ctx context.Context, dir, name string, args ...string) (string, error) {
	if er, ok := s.Run.(EnvRunner); ok && len(s.Env) > 0 {
		return er.RunEnv(ctx, dir, s.Env, name, args...)
	}
	return s.Run.Run(ctx, dir, name, args...)
}

// scratch adds a detached worktree of rev under WorkDir, named for label,
// and returns it with the function that removes it.
func (s *Scaffolder) scratch(ctx context.Context, src, rev, label string) (string, func(), error) {
	g := func(args ...string) (string, error) { return s.Run.Run(ctx, src, "git", args...) }
	wt := filepath.Join(s.WorkDir, safeRef.ReplaceAllString(label, "_"))
	_, _ = g("worktree", "remove", "--force", wt)
	if err := os.RemoveAll(wt); err != nil {
		return "", nil, err
	}
	_, _ = g("worktree", "prune")
	if _, err := g("worktree", "add", "-q", "--detach", wt, rev); err != nil {
		return "", nil, err
	}
	done := func() { _, _ = g("worktree", "remove", "--force", wt) }
	if fi, err := os.Stat(filepath.Join(wt, ".git")); err != nil || fi.IsDir() {
		// A worktree's .git is a file. Anything else isn't ours to write in.
		done()
		return "", nil, fmt.Errorf("scratch worktree %s didn't appear", wt)
	}
	return wt, done, nil
}

// runInits runs each tool's init in wt, with the target's arguments (and
// the tool's force arguments when force is set; a tool without them is
// skipped then). It returns the command lines run.
func (s *Scaffolder) runInits(ctx context.Context, wt string, t Target, runs []Run, force bool) ([]string, error) {
	var ran []string
	for _, r := range runs {
		if force && len(r.Tool.Force) == 0 {
			continue
		}
		args := append(slices.Clone(r.Tool.Init), t.Args[r.Tool.Name]...)
		if force {
			args = append(args, r.Tool.Force...)
		}
		for i := range args {
			args[i] = strings.ReplaceAll(args[i], "{version}", r.Tool.Tag(r.Version))
		}
		s.logf("  %s: %s %s", t.Label(), r.Tool.Bin, strings.Join(args, " "))
		out, err := s.runInit(ctx, wt, r.Path, args...)
		log := s.saveLog(t, r, args, out, err)
		if err != nil {
			return ran, fmt.Errorf("%s %s: %w%s", r.Tool.Name, r.Version, err, log)
		}
		if lines := r.Tool.ProblemLines(out); len(lines) > 0 {
			return ran, fmt.Errorf("%s %s: init exited 0 but reported: %s%s", r.Tool.Name, r.Version, strings.Join(lines, "; "), log)
		}
		ran = append(ran, strings.TrimSpace(r.Tool.Bin+" "+strings.Join(args, " ")))
	}
	return ran, nil
}

// baseName is a target label without a trailing note in parentheses:
// "fullsend-ai/agents" for "fullsend-ai/agents (overlay)".
func baseName(label string) string {
	if i := strings.LastIndex(label, " ("); i > 0 && strings.HasSuffix(label, ")") {
		return strings.TrimSpace(label[:i])
	}
	return label
}

// MatchTarget finds the label name stands for: itself, or the one label
// whose base name it is. It returns "" when none does, and an error when
// several do.
func MatchTarget(labels []string, name string) (string, error) {
	if slices.Contains(labels, name) {
		return name, nil
	}
	var hits []string
	for _, l := range labels {
		if strings.EqualFold(baseName(l), strings.TrimSpace(name)) {
			hits = append(hits, l)
		}
	}
	switch len(hits) {
	case 0:
		return "", nil
	case 1:
		return hits[0], nil
	}
	return "", fmt.Errorf("%s could be any of %s; name one", name, strings.Join(hits, ", "))
}

// ShortName is the shortest name MatchTarget takes for label among labels.
func ShortName(labels []string, label string) string {
	if b := baseName(label); b != label {
		if got, err := MatchTarget(labels, b); err == nil && got == label && !slices.Contains(labels, b) {
			return b
		}
	}
	return label
}
