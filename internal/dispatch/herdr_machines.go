package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// herdrAddTimeout bounds one `herdr machine add`, which prepares the
// remote herdr server over ssh.
const herdrAddTimeout = 2 * time.Minute

// HerdrRun runs herdr with args and returns its stdout. RegisterMachines
// takes one so tests needn't run herdr.
type HerdrRun func(ctx context.Context, args ...string) (string, error)

// RunHerdr runs the herdr binary.
func RunHerdr(ctx context.Context, args ...string) (string, error) {
	var stdout, stderr strings.Builder
	cmd := exec.CommandContext(ctx, herdrBinary(), args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			err = fmt.Errorf("%w: %s", err, firstLine(msg))
		}
	}
	return stdout.String(), err
}

// RegisterMachines saves in herdr (`herdr machine add <ssh> --label
// <name>`) each machine that takes agents and herdr hasn't saved, so a
// worker added to [[machines]] needs no `herdr machine add` by hand. It
// returns the machines added and, by machine, why one couldn't be. When
// herdr can't list its saved machines it adds none: a missing list must
// not look like an empty one.
func RegisterMachines(ctx context.Context, machines []Machine, run HerdrRun) (added []string, failed map[string]error, err error) {
	var want []Machine
	for _, m := range machines {
		if m.Enabled && !m.Local && !m.NoAgents && m.SSH != "" {
			want = append(want, m)
		}
	}
	if len(want) == 0 {
		return nil, nil, nil
	}
	// herdr exits 1 when a saved machine is in error yet still lists
	// every one (reachability): read the JSON whatever the exit code.
	out, runErr := run(ctx, "machine", "status", "--json")
	var entries []machineStatusEntry
	if jerr := json.Unmarshal([]byte(strings.TrimSpace(out)), &entries); jerr != nil {
		if runErr != nil {
			return nil, nil, fmt.Errorf("herdr machine status: %w", runErr)
		}
		return nil, nil, fmt.Errorf("herdr machine status: %w", jerr)
	}
	saved := map[string]bool{}
	for _, e := range entries {
		saved[e.Label] = true
	}
	for _, m := range want {
		if saved[m.Name] {
			continue
		}
		actx, cancel := context.WithTimeout(ctx, herdrAddTimeout)
		_, aerr := run(actx, "machine", "add", m.SSH, "--label", m.Name)
		cancel()
		if aerr != nil {
			if failed == nil {
				failed = map[string]error{}
			}
			failed[m.Name] = aerr
			continue
		}
		added = append(added, m.Name)
	}
	return added, failed, nil
}

// firstLine is s up to its first newline.
func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}
