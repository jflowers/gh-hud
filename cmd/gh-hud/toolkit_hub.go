package main

// gh-hud toolkit status|rollout|cancel|retry|dismiss|check|drift|fix: drive
// the hub's rollout coordinator (issues #75, #77).

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/shellquote"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

func runToolkitHub(args []string, stdout, stderr io.Writer) int {
	cmd := args[0]
	fs := flag.NewFlagSet("toolkit "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	hf := addHubFlags(fs)
	rest, err := parseInterleaved(fs, args[1:])
	if err != nil {
		return 2
	}
	// Check the arguments before dialing, so a usage error never waits on
	// a hub.
	switch {
	case cmd == "status" || cmd == "check" || cmd == "drift":
		if len(rest) != 0 {
			fmt.Fprintf(stderr, "gh-hud toolkit %s: takes no arguments\n", cmd)
			return 2
		}
	case cmd == "fix":
		if len(rest) != 1 {
			fmt.Fprintln(stderr, "gh-hud toolkit fix: want one repo (as gh-hud toolkit status lists it under DRIFT; an overlay by its name without the parenthesized note)")
			return 2
		}
	case cmd == "rollout" || cmd == "approve":
		if len(rest) != 1 {
			fmt.Fprintf(stderr, "gh-hud toolkit %s: want one tool[@version]\n", cmd)
			return 2
		}
	case len(rest) != 1:
		fmt.Fprintf(stderr, "gh-hud toolkit %s: want one rollout (tool@version)\n", cmd)
		return 2
	}
	c, err := dialHub(hf)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud toolkit %s: %v\n", cmd, err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	fail := func(err error) int {
		if errors.Is(err, hub.ErrNoToolkit) {
			err = errors.New("the hub runs no toolkit: it needs ~/.config/gh-hud/toolkit.toml (or [toolkit] manifest), and turns it on once that appears")
		}
		fmt.Fprintf(stderr, "gh-hud toolkit %s: %v\n", cmd, err)
		return 1
	}
	switch cmd {
	case "status":
		s := c.Snapshot()
		if s.Toolkit == nil {
			return fail(hub.ErrNoToolkit)
		}
		printToolkit(*s.Toolkit, stdout)
		return 0
	case "check":
		if err := c.ToolkitControl(ctx, hub.ToolkitCheck, ""); err != nil {
			return fail(err)
		}
		fmt.Fprintln(stdout, "checking; see gh-hud toolkit status in a minute")
		return 0
	case "drift":
		if err := c.ToolkitControl(ctx, hub.ToolkitDrift, ""); err != nil {
			return fail(err)
		}
		fmt.Fprintln(stdout, "checking every repo's scaffold against the pins; see gh-hud toolkit status in a few minutes")
		return 0
	case "fix":
		if err := c.ToolkitFixDrift(ctx, rest[0]); err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "fixing %s: a scaffold PR at the pins; see gh-hud toolkit status\n", rest[0])
		return 0
	case "rollout", "approve":
		tool, version, _ := strings.Cut(rest[0], "@")
		id, err := c.ToolkitRollout(ctx, tool, version)
		if err != nil {
			return fail(err)
		}
		fmt.Fprintf(stdout, "rolling out %s; follow it with gh-hud toolkit status or T in gh-hud\n", id)
		return 0
	}
	action := map[string]hub.ToolkitAction{
		"cancel": hub.ToolkitCancel, "retry": hub.ToolkitRetry, "dismiss": hub.ToolkitDismiss, "decline": hub.ToolkitDismiss,
	}[cmd]
	if err := c.ToolkitControl(ctx, action, rest[0]); err != nil {
		return fail(err)
	}
	fmt.Fprintf(stdout, "%s: %s\n", rest[0], cmd)
	return 0
}

// printToolkit prints tools, then rollouts with their targets.
func printToolkit(s toolkit.Snapshot, w io.Writer) {
	if s.Err != "" {
		fmt.Fprintln(w, "error:", s.Err)
	}
	checked := "not yet"
	if !s.CheckedAt.IsZero() {
		checked = s.CheckedAt.Local().Format("15:04")
	}
	if s.Checking {
		checked += " (checking now)"
	}
	fmt.Fprintf(w, "checked %s\n\n", checked)
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TOOL\tPIN\tHERE\tLATEST\tREPOS")
	for _, t := range s.Tools {
		latest := orDash(t.Latest)
		if c := toolkitNewer(t.Latest, t.Pin); c {
			latest += " ⬆"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", t.Name, orDash(t.Pin), orDash(t.Applied), latest, repoSummary(t))
	}
	_ = tw.Flush()
	printDrift(s, w)
	if len(s.Rollouts) == 0 {
		return
	}
	fmt.Fprintln(w, "\nROLLOUTS")
	for _, r := range s.Rollouts {
		fmt.Fprintf(w, "%s  %s  %s\n", r.ID, r.Stage, r.Summary())
		if r.Stage == toolkit.StageProposed && r.NotesURL != "" {
			fmt.Fprintf(w, "  release  %s (gh-hud toolkit approve|decline %s)\n", r.NotesURL, r.ID)
		}
		if r.PinPR != "" {
			fmt.Fprintf(w, "  pin  %s %s\n", r.PinPR, strings.ToLower(r.PinState))
		}
		for _, t := range r.Targets {
			where := t.URL
			if where == "" {
				where = t.Detail
			}
			state := string(t.Status)
			if t.PRState != "" {
				state = strings.ToLower(t.PRState)
			}
			if why := t.NeedsYou(); why != "" {
				state += " (" + why + ")"
			}
			fmt.Fprintf(w, "  %s  %s  %s\n", t.Target, state, where)
		}
	}
}

// printDrift prints each target's scaffold against the pins.
func printDrift(s toolkit.Snapshot, w io.Writer) {
	if len(s.Drift) == 0 && s.DriftErr == "" && !s.DriftChecking {
		return
	}
	when := "not yet"
	if !s.DriftAt.IsZero() {
		when = s.DriftAt.Local().Format("Jan 2 15:04")
	}
	if s.DriftChecking {
		when += " (checking now)"
	}
	fmt.Fprintf(w, "\nDRIFT (checked %s)\n", when)
	if s.DriftErr != "" {
		fmt.Fprintln(w, "  the last check failed:", s.DriftErr)
	}
	labels := make([]string, len(s.Drift))
	for i, d := range s.Drift {
		labels[i] = d.Target
	}
	for _, d := range s.Drift {
		line := fmt.Sprintf("  %s  %s", d.Target, d.Status)
		if d.Status != toolkit.DriftNone {
			line += "  " + d.Summary()
		}
		switch {
		case d.Fixing:
			line += "  (fixing)"
		case d.Fix != "":
			line += "  fix: " + d.Fix
		case d.FixErr != "":
			line += "  fix failed: " + d.FixErr
		case d.Fixable():
			line += "  (gh-hud toolkit fix " + shellWord(toolkit.ShortName(labels, d.Target)) + ")"
		}
		fmt.Fprintln(w, line)
		for _, f := range d.Stale {
			fmt.Fprintln(w, "    skipped by the init, differs from the release:", f)
		}
		for _, f := range d.Accepted {
			fmt.Fprintln(w, "    customized on purpose (accept_stale):", f)
		}
	}
}

// repoSummary counts a tool's targets by scaffolded version.
func repoSummary(t toolkit.ToolStatus) string {
	if !t.Scaffolds {
		return "-"
	}
	at, unknown, unread := 0, 0, 0
	for _, r := range t.Repos {
		switch {
		case r.Err != "":
			unread++
		case r.Version == "":
			unknown++
		case r.Version == t.Pin:
			at++
		}
	}
	s := fmt.Sprintf("%d/%d at pin", at, len(t.Repos))
	if unknown > 0 {
		s += fmt.Sprintf(", %d never scaffolded by gh-hud", unknown)
	}
	if unread > 0 {
		s += fmt.Sprintf(", %d unreadable", unread)
	}
	return s
}

func toolkitNewer(latest, pin string) bool {
	return toolkit.Newer(latest, pin)
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// shellWord quotes s for a shell when it needs it: a word with none of the
// metacharacters the guard rejects passes through unquoted, and anything
// else is quoted by shellquote.Quote, the codebase's single implementation
// of the single-quote escape (issue #755).
func shellWord(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t'\"$`\\!*?[](){};&|<>#~") {
		return s
	}
	return shellquote.Quote(s)
}
