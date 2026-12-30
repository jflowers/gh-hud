package main

// gh-hud supervisor: settle the holds delegated decisions sit in
// (specs/259-delegate-decisions-by-kind). An objection window is the
// time-bounded hold a delegated epic_plan sits in after a council agreed
// to its plan; approve applies the plan at once, object closes the
// window without applying (FR-012). windows lists the open holds — the
// discovery path when the notification scrolled away. pause pulls the
// delegation brake (FR-019): the owner's emergency stop — every
// delegated kind waits for the owner while it holds. resume lifts it
// (FR-021): exactly the kinds the delegate config lists coming back.

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/hub"
)

const supervisorUsage = `usage: gh-hud supervisor windows               list the open objection windows
       gh-hud supervisor approve <window-id>   apply the plan the window holds, now
       gh-hud supervisor object <window-id>    close the window without applying
       gh-hud supervisor pause                 stop all delegation at once: every delegated kind waits for you
       gh-hud supervisor resume                lift the delegation brake: only the kinds in delegate come back

The window id is what the notification named, and gh-hud supervisor windows
lists the open ones: epicPlan|<repo>|<planHash>.

-hub/-token-file reach a hub on another machine (see gh-hud status -h).
`

func runSupervisor(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("supervisor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	hf := addHubFlags(fs)
	fs.Usage = func() { fmt.Fprint(stderr, supervisorUsage) }
	args, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	if len(args) == 0 {
		fs.Usage()
		return 2
	}
	cmd, rest := args[0], args[1:]
	// windows is the read: the open holds, no window id to validate, so it
	// goes straight to the hub — its own dial, keeping the exits' flow
	// (validate the id, then dial) untouched below.
	if cmd == "windows" {
		if len(rest) != 0 {
			fmt.Fprintln(stderr, "gh-hud supervisor windows: takes no arguments")
			return 2
		}
		c, err := dialHub(hf)
		if err != nil {
			fmt.Fprintf(stderr, "gh-hud supervisor: %v\n", err)
			return 1
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return supervisorWindows(ctx, c, stdout, stderr)
	}
	// pause is the brake's pull (FR-019): the emergency stop. Like its
	// lift it takes no id — the act names itself — so it dials straight,
	// keeping the exits' flow (validate the id, then dial) untouched
	// below.
	if cmd == "pause" {
		if len(rest) != 0 {
			fmt.Fprintln(stderr, "gh-hud supervisor pause: takes no arguments")
			return 2
		}
		c, err := dialHub(hf)
		if err != nil {
			fmt.Fprintf(stderr, "gh-hud supervisor: %v\n", err)
			return 1
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return supervisorPause(ctx, c, stdout, stderr)
	}
	// resume is the brake's lift (FR-021): no id to validate — the act
	// names itself — so, like windows, it dials straight, keeping the
	// exits' flow (validate the id, then dial) untouched below.
	if cmd == "resume" {
		if len(rest) != 0 {
			fmt.Fprintln(stderr, "gh-hud supervisor resume: takes no arguments")
			return 2
		}
		c, err := dialHub(hf)
		if err != nil {
			fmt.Fprintf(stderr, "gh-hud supervisor: %v\n", err)
			return 1
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return supervisorResume(ctx, c, stdout, stderr)
	}
	if cmd != "approve" && cmd != "object" {
		fs.Usage()
		return 2
	}
	if len(rest) != 1 {
		fmt.Fprintf(stderr, "gh-hud supervisor %s: want one window id (epicPlan|<repo>|<planHash>)\n", cmd)
		return 2
	}
	c, err := dialHub(hf)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud supervisor: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if cmd == "approve" {
		err = c.ApproveObjectionWindow(ctx, rest[0])
	} else {
		err = c.ObjectObjectionWindow(ctx, rest[0])
	}
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud supervisor %s: %v\n", cmd, err)
		return 1
	}
	if cmd == "approve" {
		fmt.Fprintf(stdout, "%s: plan applied\n", rest[0])
	} else {
		fmt.Fprintf(stdout, "%s: closed without applying\n", rest[0])
	}
	return 0
}

// supervisorReader is what gh-hud supervisor windows needs from the hub:
// the one read the act runs, fail-loud — an unreachable hub says so
// rather than answering from a snapshot cached earlier.
type supervisorReader interface {
	Fetch(ctx context.Context) (hub.Snapshot, error)
}

// supervisorPauser is what gh-hud supervisor pause needs from the hub:
// the one act it runs — a seam shaped like supervisorReader's, so the
// command's own test needs no hub; a fake answers.
type supervisorPauser interface {
	PauseDelegation(ctx context.Context) error
}

// supervisorPause pulls the delegation brake (specs/259, FR-019): the
// owner's emergency stop. The line it prints carries what the FR
// promises: everything stops at once — every delegated kind waits for
// the owner — and the brake is durable, so only the resume lifts it.
func supervisorPause(ctx context.Context, c supervisorPauser, stdout, stderr io.Writer) int {
	if err := c.PauseDelegation(ctx); err != nil {
		fmt.Fprintf(stderr, "gh-hud supervisor pause: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "delegation paused: every delegated kind waits for you until you resume")
	return 0
}

// supervisorResumer is what gh-hud supervisor resume needs from the hub:
// the one act it runs — a seam shaped like supervisorReader's, so the
// command's own test needs no hub; a fake answers.
type supervisorResumer interface {
	ResumeDelegation(ctx context.Context) error
}

// supervisorResume lifts the delegation brake (specs/259, FR-021): the
// owner act that ends the pause (FR-019). The line it prints carries the
// boundedness the FR promises: what comes back is never the whole
// delegation the pause stopped, but exactly the kinds the delegate
// config lists — the config's word, not the resume's memory.
func supervisorResume(ctx context.Context, c supervisorResumer, stdout, stderr io.Writer) int {
	if err := c.ResumeDelegation(ctx); err != nil {
		fmt.Fprintf(stderr, "gh-hud supervisor resume: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "delegation resumed: only the kinds in delegate run again")
	return 0
}

// supervisorWindows lists the open objection windows (specs/259, T033):
// the discovery path when the notification scrolled away — one line per
// open hold, oldest opened first (the snapshot's order), carrying the id
// approve and object take plus what makes the line readable: the epic,
// when it opened, how long it runs, and — when the count fell back to
// UTC because the zone could not be determined — that it did. An empty
// list says so on stderr and exits 0, the shape `gh-hud decisions`'s
// empty page set (specs/258): the owner needs nothing, and a script
// piping the list still reads a quiet stdout.
func supervisorWindows(ctx context.Context, c supervisorReader, stdout, stderr io.Writer) int {
	snap, err := c.Fetch(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud supervisor windows: %v\n", err)
		return 1
	}
	ws := snap.ObjectionWindows
	if len(ws) == 0 {
		fmt.Fprintln(stderr, "no open windows")
		return 0
	}
	for _, w := range ws {
		line := fmt.Sprintf("%s  %s  opened %s, runs %s counted",
			w.ID, w.EpicRef, w.OpenedAt.Local().Format(windowOpenedDisplay), windowCount(w.CountedDuration))
		if w.TZFallbackUTC {
			line += " [UTC fallback]"
		}
		fmt.Fprintln(stdout, line)
	}
	return 0
}

// windowOpenedDisplay stamps a window's line the way the decisions page
// stamps its entries: the local clock, to the minute.
const windowOpenedDisplay = "2006-01-02 15:04"

// windowCount renders a window's CountedDuration in the words the
// window-opened notification already taught — "4h", "1h30m", never Go's
// "4h0m0s" with its trailing zero seconds. It is the CLI's twin of the
// hub's objectionWindowCount (hub.go), pinned by test so the two cannot
// drift: every config value is whole minutes, so the rounding loses
// nothing, and a hand-built hub's stranger remainder rounds the same
// way there.
func windowCount(d time.Duration) string {
	d = d.Round(time.Minute)
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return strings.TrimSuffix(d.String(), "0s")
}
