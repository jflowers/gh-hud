package testutil

import (
	"context"
	"fmt"
	"os"
	"os/exec"
)

// PinnedBinary returns the opencode binary a pinned-binary test
// should run: $OPENCODE_BIN when the CI leg (or a local run)
// exported it. ok is false when the variable is unset or empty — a
// test then skips its real-binary paths rather than reaching for the
// developer's own opencode, which would read the developer's state
// (AGENTS.md). Only this helper reads OPENCODE_BIN; production code
// never does (design D4).
func PinnedBinary() (bin string, ok bool) {
	bin = os.Getenv("OPENCODE_BIN")
	if bin == "" {
		return "", false
	}
	return bin, true
}

// VersionProbe returns a local opencode-version probe that runs
// `bin --version`, matching the output contract of dispatch's own
// localOpencodeVersion: stdout verbatim on success — the same bytes
// parseOpencodeVersion reads — and the run failure wrapped with the
// command on error. A test injects the pinned binary through the
// same hook (d.ocLocal) the real probe runs behind, so the dispatch
// path executes unchanged.
func VersionProbe(bin string) func(ctx context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		out, err := exec.CommandContext(ctx, bin, "--version").Output()
		if err != nil {
			return "", fmt.Errorf("%s --version: %w", bin, err)
		}
		return string(out), nil
	}
}
