package main

// gh-hud supervisor: settle the holds delegated decisions sit in
// (specs/259-delegate-decisions-by-kind). An objection window is the
// time-bounded hold a delegated epic_plan sits in after a council agreed
// to its plan; approve applies the plan at once, object closes the
// window without applying (FR-012).

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"
)

const supervisorUsage = `usage: gh-hud supervisor approve <window-id>   apply the plan the window holds, now
       gh-hud supervisor object <window-id>    close the window without applying

The window id is what the notification named: epicPlan|<repo>|<planHash>.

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
