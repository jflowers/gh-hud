package dispatch

// The ripwire trial (jflowers/gh-hud#626): an A/B test of whether
// ripwire's own session-start workflow text cuts the tokens and tool calls
// of dispatched opencode agents without hurting their work.
//
//   - control gets today's dispatch, with RIPWIRE_LEGEND_SEEN=0 so the
//     globally installed legend-seen plugin stays off.
//   - ripwire gets hooks/ripwire-workflow.md from the machine's mise
//     install of ripwire, as shipped (never vendored or paraphrased, so
//     the text always matches the binary and follows the mise pin), in
//     opencode's instructions, and RIPWIRE_LEGEND_SEEN=1.
//
// The arm is a hash of the item ref, so every run on one PR or issue
// (review, feedback, re-review) stays in one arm. Lean runs (other CLIs)
// and runs outside dispatchCore (supervisor, distill) are not in it.
// Both arms run only on a machine where the workflow file is found, so the
// arms see the same machines. Each run records its arm, the ripwire version
// and whether the legend-seen plugin was installed.

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"

	"github.com/jflowers/gh-hud/internal/model"
)

const (
	armControl = "control"
	armRipwire = "ripwire"

	// ripwireTrialSalt names this trial in the hash: a later trial
	// changes it to draw fresh arms.
	ripwireTrialSalt = "ripwire-trial-1|"
)

// ripwireArm is the arm a dispatch of task on it runs in, "" when it isn't
// in the trial.
func ripwireArm(o Options, task Task, it model.Item) string {
	if !o.RipwireTrial.Enabled || taskAgent(task) != "" {
		return ""
	}
	base := string(TaskBase(task))
	owner, _, _ := strings.Cut(it.Repo, "/")
	for _, x := range o.RipwireTrial.Exclude {
		if strings.EqualFold(x, it.Repo) || strings.EqualFold(x, owner) || strings.EqualFold(x, base) {
			return ""
		}
	}
	h := fnv.New32a()
	h.Write([]byte(ripwireTrialSalt + it.Ref()))
	if h.Sum32()%2 == 0 {
		return armControl
	}
	return armRipwire
}

// ripwireInfo is what the machine has of ripwire.
type ripwireInfo struct {
	Workflow   string // absolute path of hooks/ripwire-workflow.md
	Version    string // e.g. 0.7.2
	LegendSeen bool   // the opencode legend-seen plugin is installed
}

// ripwireScript prints the workflow file's path, ripwire's version and
// whether the legend-seen plugin is installed, one per line.
//
//nolint:gosec // G101: a shell script; it holds no credential
const ripwireScript = `d=$(mise where github:redhat-et/ripwire 2>/dev/null) || { echo "ripwire is not installed through mise" >&2; exit 1; }
f="$d/hooks/ripwire-workflow.md"
[ -f "$f" ] || { echo "no $f" >&2; exit 1; }
v=$("$d/ripwire" --version 2>/dev/null | head -n 1)
l=0
for p in "$HOME/.config/opencode/plugin/ripwire-legend-seen.js" "$HOME/.config/opencode/plugins/ripwire-legend-seen.js"; do
  [ -e "$p" ] && l=1
done
printf '%s\n%s\n%s\n' "$f" "$v" "$l"
`

// prepareRipwire reads ripwireInfo on machine m. A machine without the
// workflow file refuses a trial dispatch in either arm, and placement
// moves on.
func prepareRipwire(ctx context.Context, m Machine) (ripwireInfo, error) {
	out, err := m.shell(ctx, ripwireScript)
	if err != nil {
		if !m.Local {
			return ripwireInfo{}, fmt.Errorf("%w: ripwire: %w", errMachineUnreachable, err)
		}
		return ripwireInfo{}, fmt.Errorf("ripwire trial: %w", err)
	}
	return parseRipwireInfo(out)
}

func parseRipwireInfo(out string) (ripwireInfo, error) {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "/") {
		return ripwireInfo{}, fmt.Errorf("ripwire trial: unexpected answer %q", out)
	}
	ver := ""
	if f := strings.Fields(lines[1]); len(f) > 1 && f[0] == "ripwire" {
		ver = f[1]
	}
	return ripwireInfo{Workflow: lines[0], Version: ver, LegendSeen: lines[2] == "1"}, nil
}

// withRipwire adds arm's part of the trial to s.
func (s agentSetup) withRipwire(arm string, info ripwireInfo) agentSetup {
	s.Arm, s.Ripwire, s.LegendSeen = arm, info.Version, info.LegendSeen
	if arm == armRipwire {
		s.Instructions = append(s.Instructions, info.Workflow)
		s.Env = append(s.Env, "RIPWIRE_LEGEND_SEEN=1")
	} else {
		s.Env = append(s.Env, "RIPWIRE_LEGEND_SEEN=0")
	}
	return s
}
