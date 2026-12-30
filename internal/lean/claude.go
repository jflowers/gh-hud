package lean

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// A Claude Code supervisor run (add-claude-code-as-a-supervisor-backend)
// is a lean run's machinery pointed at a supervisor brief instead of a
// coding task: the same CLI and protocol layer, a different argv, a
// config dir of its own, and a binary the hub gates before it execs.
// The seams here build what one run needs — argv, env, config dir, the
// gate — and dispatch (supervisor_run.go) wires them into askAgent.

// SupervisorArgs is a Claude supervisor run's argv: lean's Args with the
// answer schema spliced in. --json-schema rides just before the prompt —
// Args ends with the prompt, and flags must come before it — so the CLI
// validates its reply against schema, the Decision/Action answer shared
// with the opencode harness (supervisor-claude-backend-FR-002), instead
// of leaving the harness to fish free text out of the transcript. Args
// carries the rest: -p, --strict-mcp-config, the Boundary rule in the
// system prompt. Only the case kind's Decision answer has a schema;
// the other kinds' answers have their own shapes and their own checks,
// so an empty schema leaves Args as it was — no --json-schema, the
// check the only validator. The splice leans on Args' contract — the
// prompt is always last, so len(args)-1 is the flag slot ahead of it —
// and an argv without one is refused as an error, not a panic: the
// caller fails closed where the failure is named.
func SupervisorArgs(cfg config.AgentConfig, session, title, rules, schema, prompt string) ([]string, error) {
	args := Args(cfg, session, title, rules, prompt)
	if len(args) == 0 {
		return nil, errors.New("the claude argv has no prompt to precede: Args returned no arguments")
	}
	if schema == "" {
		return args, nil
	}
	return slices.Insert(args, len(args)-1, "--json-schema", schema), nil
}

// SupervisorEnv is the environment a Claude supervisor run starts from:
// lean's scrubbing, then the supervisor's own isolation. What the run
// may see of the hub's credentials is explicit, never inherited: the
// CLI's config moves to the isolated dir (configDir — a CLAUDE_CONFIG_DIR
// or CLAUDE_CODE_OAUTH_TOKEN the hub itself runs under would change who
// the run is and who pays for it, so both go, and the run logs in with
// the CLI's own login stored in that dir), and every GH* and GITHUB*
// variable goes too, so no hub gh credential rides along implicitly.
// SupervisorTokenExport puts the one token the run's read-only gh
// allowlist needs back, as the wrapper's shell line — the value never
// passes through gh-hud, which an env slice here would make it do.
// dropTokens (as in Env) names anything else that must not arrive, the
// bot token included. Nothing here logs: values it drops must never
// reach a log line or a state file (FR-002).
func SupervisorEnv(env []string, configDir string, dropTokens ...string) []string {
	out := Env(env, dropTokens...)
	// Env keeps CLAUDE_CONFIG_DIR and CLAUDE_CODE_OAUTH_TOKEN for a lean
	// run (the CLI's own login); the supervisor's run starts from its own
	// dir instead, so both are dropped here rather than trusted to be
	// absent from the hub's environment.
	out = slices.DeleteFunc(out, func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		// GH* and GITHUB* are separate prefixes: GITHUB_TOKEN doesn't
		// start with "GH", so both are named (FR-002).
		return k == "CLAUDE_CONFIG_DIR" || k == "CLAUDE_CODE_OAUTH_TOKEN" ||
			strings.HasPrefix(k, "GH") || strings.HasPrefix(k, "GITHUB")
	})
	if configDir != "" { // "" is the caller's wiring error; set nothing rather than point the CLI at ""
		out = append(out, "CLAUDE_CONFIG_DIR="+configDir)
	}
	return out
}

// SupervisorTokenExport is the shell line that hands a Claude supervisor
// run its gh credentials the way the hub's own gh wrapper gets them
// (identity.go's botExport): GH_TOKEN exported from tokenVar — the
// variable the wrapper loads from agent-env — then the variable unset,
// so the run holds one copy of the token, under the one name gh reads.
// The token's value never passes through gh-hud (identity.go's rule:
// only lines naming the variable are built), which is why SupervisorEnv
// sets no GH_TOKEN: the wrapper that runs the argv runs this line first.
// The unset also covers a token variable a careless caller left in the
// env SupervisorEnv built.
func SupervisorTokenExport(tokenVar string) string {
	return "export GH_TOKEN=\"$" + tokenVar + "\"\nunset " + tokenVar
}

// SupervisorConfigDir is a Claude supervisor run's own config dir,
// <stateDir>/supervisor/claude, so the run loads none of the hub user's
// Claude settings, plugins or MCP servers — the isolation opencode gets
// from OPENCODE_CONFIG_DIR (FR-002). It is created readable only by the
// owner, and nothing about the path can be traversed: each component
// from the state dir down is checked with Lstat — a planted symlink is
// refused, never followed — and made with Mkdir rather than MkdirAll,
// which follows whatever it meets; the finished directory must also
// resolve (EvalSymlinks) under the state dir's own resolved path, so
// everything the run reads and writes is anchored where stateDir really
// is. An existing directory keeps its place, tightened to 0700.
func SupervisorConfigDir(stateDir string) (string, error) {
	if stateDir == "" {
		return "", errors.New("supervisor config dir: no state directory")
	}
	root, err := filepath.Abs(stateDir)
	if err != nil {
		return "", fmt.Errorf("supervisor config dir: %w", err)
	}
	dir := root
	for _, part := range []string{"supervisor", "claude"} {
		if dir, err = makeSupervisorDir(dir, part); err != nil {
			return "", err
		}
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: a directory, and 0700 is FR-002's requirement
		return "", fmt.Errorf("supervisor config dir %s: %w", dir, err)
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("supervisor config dir %s: %w", dir, err)
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("supervisor config dir %s: %w", root, err)
	}
	if !strings.HasPrefix(realDir+string(os.PathSeparator), realRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("supervisor config dir %s resolves outside %s", dir, root)
	}
	return dir, nil
}

// makeSupervisorDir makes parent/part a directory a supervisor run may
// own. Already there, it must be a plain directory — a symlink is
// refused, never followed (FR-002). Missing, it is made with Mkdir, not
// MkdirAll, so a link planted in the gap fails the call instead of being
// traversed; whatever a race put there between the Lstat and the Mkdir
// must still be a directory or the call fails. The caller tightens the
// last component's mode.
func makeSupervisorDir(parent, part string) (string, error) {
	dir := filepath.Join(parent, part)
	fi, err := os.Lstat(dir)
	switch {
	case err == nil:
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return "", fmt.Errorf("supervisor config dir %s: %s is in the way", dir, fi.Mode())
		}
	case errors.Is(err, os.ErrNotExist):
		if err := os.Mkdir(dir, 0o700); err != nil {
			if fi, statErr := os.Lstat(dir); statErr != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
				return "", fmt.Errorf("supervisor config dir %s: %w", dir, err)
			}
		}
	default:
		return "", fmt.Errorf("supervisor config dir %s: %w", dir, err)
	}
	return dir, nil
}

// plainFileName says whether name is a plain file name: the dir it names
// is the run's own, and a path out of it is refused.
func plainFileName(name string) bool {
	return name != "" && name == filepath.Base(name) && name != "." && name != ".."
}

// createSupervisorTemp creates the temp file with O_EXCL and O_NOFOLLOW,
// so a planted link or file is refused rather than followed or
// truncated. A crash between the create and the rename strands the temp
// file, and O_EXCL would then refuse every later write — an isolation
// failure with no way out — so a temp that is a plain file is removed
// for exactly one retry; a link or a directory in its place still
// refuses. Whatever a race puts back before the retry fails O_EXCL
// again.
func createSupervisorTemp(tmp string) (*os.File, error) {
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, os.ErrExist) {
		// The residue is ours only when it is a plain file: a planted
		// link or directory stays, and the write keeps failing closed
		// exactly as FR-002 means it to.
		if fi, statErr := os.Lstat(tmp); statErr == nil && fi.Mode().IsRegular() {
			if rmErr := os.Remove(tmp); rmErr == nil {
				f, err = os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o600)
			}
		}
	}
	return f, err
}

// WriteSupervisorFile writes dir/name, a file inside the supervisor's
// config dir (FR-002): createSupervisorTemp creates the temp beside the
// destination — created O_EXCL and O_NOFOLLOW, so a planted link or
// file is refused rather than followed or truncated — then a rename,
// which replaces whatever stands at name (a planted symlink included,
// without following it) and lands the file whole at mode 0600. name must
// be a plain file name: the dir it names is the run's own, and a path
// out of it is refused.
func WriteSupervisorFile(dir, name string, data []byte) error {
	if !plainFileName(name) {
		return fmt.Errorf("supervisor file %q: not a plain file name", name)
	}
	dst := filepath.Join(dir, name)
	tmp := dst + ".tmp"
	f, err := createSupervisorTemp(tmp)
	if err != nil {
		return fmt.Errorf("write supervisor file %s: %w", dst, err)
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp) // leave no half-written temp behind for the next write's O_EXCL to trip on
		if werr != nil {
			return fmt.Errorf("write supervisor file %s: %w", dst, werr)
		}
		return fmt.Errorf("write supervisor file %s: %w", dst, cerr)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("write supervisor file %s: %w", dst, err)
	}
	return nil
}

// maxSessionID is the most characters a reported session id may carry
// (FR-004): far past any real id, small enough that a flood can't ride
// --session-id past the shape check that guards it.
const maxSessionID = 128

// sessionShape is the id a Claude run may report and a retry may resume
// with --session-id (FR-004): `^[A-Za-z0-9_-]+$`. The id is untrusted
// agent output — the shape is what keeps a smuggled value from reaching
// any argv, the same trust versionShape gives the binary gate's pin.
var sessionShape = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// SupervisorSession is the session id a Claude supervisor run's stream
// reported — the id a retry resumes with --session-id (FR-004). Any
// stream event may carry session_id; the first one that does decides,
// and only an id of sessionShape at most maxSessionID long is returned.
// No id at all — or one carrying anything the shape refuses — returns
// "", and the caller's retry starts a fresh session carrying the full
// brief: the reported value reaches no argv.
func SupervisorSession(out []byte) string {
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			SessionID string `json:"session_id"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.SessionID == "" {
			continue
		}
		if len(ev.SessionID) > maxSessionID || !sessionShape.MatchString(ev.SessionID) {
			return ""
		}
		return ev.SessionID
	}
	return ""
}

// MinClaudeVersion is the oldest Claude Code a supervisor run will exec
// (FR-002): the release this harness was verified against, which carries
// every flag the harness passes and the headless --json-schema fixes
// logged through 2.1.290 (structured output no longer vanishing, or
// erroring on a success, mid-run). The gate refuses anything older with
// nothing that can bypass it; newer passes. Raise the pin as the harness
// needs newer behavior; never lower it to make an installed binary pass.
const MinClaudeVersion = "2.1.352"

// versionShape is the version token the gate accepts from
// `claude --version`: strict major.minor.patch, digits only, each part
// short of any int overflow. The binary is untrusted until gated, so its
// reply is never echoed as-is; only a token this shape is ever quoted,
// and a reply without one is refused as unparseable.
var versionShape = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)

// checksumShape is the hex digest a checksum beside the binary holds.
var checksumShape = regexp.MustCompile(`^[0-9a-f]{64}$`)

// SupervisorBinary gates the claude binary a Claude supervisor run would
// exec, and returns its path and version. It resolves through Binary —
// the hub PATH's trust boundary, documented there — and on macOS checks
// the code signature before anything runs: Anthropic's own verifies the
// binary, a broken one is refused with nothing that can bypass it, and
// none, or someone else's, leaves it unverified (signedByAnthropic). It
// then runs `--version`
// under a scrubbed env (the binary isn't trusted yet, so it gets none of
// the hub's model keys), and pins what it printed against
// MinClaudeVersion: older is refused, unbypassably (FR-002). Then, where
// the distribution ships verification material, it is verified before
// exec: a <binary>.sha256 beside the binary, in sha256sum form, must
// match the binary's hash, and a failed check is refused with nothing
// that can bypass it either. No claude distribution ships sigstore
// provenance beside the binary today; one that starts to must extend
// this gate rather than ride the unverified path. With no signature and
// no checksum the binary is unverified: refused unless allowUnverified
// ([agents.claude] allow_unverified) is set, and then the run proceeds
// with the version this returns recorded in the run log for audit — the
// one deliberate unverified exec the hub allows.
func SupervisorBinary(ctx context.Context, allowUnverified bool) (string, string, error) {
	bin, err := Binary()
	if err != nil {
		return "", "", err
	}
	// A hung --version must not hang a supervisor pass; 30s mirrors
	// Ready, whose probe this matches in spirit.
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	signed, err := signedByAnthropic(ctx, bin)
	if err != nil {
		return "", "", err
	}
	cmd := exec.CommandContext(ctx, bin, "--version")
	cmd.Env = Env(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return "", "", fmt.Errorf("claude %s --version: %w", bin, err)
	}
	version, ok := parseVersion(string(out))
	if !ok {
		return "", "", fmt.Errorf("claude %s printed no version the gate can pin", bin)
	}
	if old, ok := below(version, MinClaudeVersion); ok && old {
		return "", "", fmt.Errorf("claude %s is older than the pinned minimum %s", version, MinClaudeVersion)
	}
	present, err := checksum(bin)
	if err != nil {
		return "", "", err
	}
	if !signed && !present && !allowUnverified {
		return "", "", fmt.Errorf("claude %s is unverified (no Anthropic signature, no checksum beside it); set [agents.claude] allow_unverified to run it anyway", bin)
	}
	return bin, version, nil
}

// codesignPath is macOS's signature checker, by its full path so PATH
// can't choose it; "" where the platform has none. A var for tests.
var codesignPath = func() string {
	if runtime.GOOS == "darwin" {
		return "/usr/bin/codesign"
	}
	return ""
}()

// anthropicRequirement is the code requirement Claude Code's macOS
// binary meets: its identifier, signed with a Developer ID certificate
// (the two field checks) that Apple issued to Anthropic's team.
const anthropicRequirement = `anchor apple generic and identifier "com.anthropic.claude-code"` +
	` and certificate 1[field.1.2.840.113635.100.6.2.6] exists` +
	` and certificate leaf[field.1.2.840.113635.100.6.1.13] exists` +
	` and certificate leaf[subject.OU] = "Q6L2SF6YDW"`

// signedByAnthropic says whether bin carries Anthropic's code signature
// and still matches it. False with no error is a binary with no
// signature, or a sound one that isn't Anthropic's (codesign's exit 3):
// unverified, which the caller decides about. Anything else, a binary
// changed since it was signed above all, is an error. codesign's output
// names the file and is never echoed.
func signedByAnthropic(ctx context.Context, bin string) (bool, error) {
	if codesignPath == "" {
		return false, nil
	}
	cmd := exec.CommandContext(ctx, codesignPath, "--verify", "--strict", "-R="+anthropicRequirement, bin) //nolint:gosec // fixed tool and requirement; bin is the path Binary resolved
	cmd.Env = append(Env(os.Environ()), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false, fmt.Errorf("check the signature of claude %s: %w", bin, err)
	}
	if exit.ExitCode() == 3 || bytes.Contains(out, []byte("code object is not signed at all")) {
		return false, nil
	}
	return false, fmt.Errorf("claude %s has a signature that doesn't verify: the binary may have been changed since it was signed", bin)
}

// parseVersion reads a `claude --version` reply: the first
// whitespace-separated token shaped like a version. Nothing else in the
// reply is trusted or kept — the reply is untrusted output, and the
// token's strict shape is what sanitizes it.
func parseVersion(reply string) (string, bool) {
	for _, f := range strings.Fields(reply) {
		if versionShape.MatchString(f) {
			return f, true
		}
	}
	return "", false
}

// below reports whether v sorts before pin; ok is false when either
// won't parse, which the gate treats as unparseable rather than guess —
// a pin against a version it can't read is no pin.
func below(v, pin string) (is, ok bool) {
	pv, okv := versionParts(v)
	pm, okm := versionParts(pin)
	if !okv || !okm {
		return false, false
	}
	for i := range pv {
		if pv[i] != pm[i] {
			return pv[i] < pm[i], true
		}
	}
	return false, true
}

// versionParts is v's major, minor and patch numbers; ok is false when
// a part won't parse as an int. versionShape's digit bound makes that
// impossible for anything that got through it — the belt behind the
// regex's suspenders.
func versionParts(v string) ([3]int, bool) {
	var parts [3]int
	for i, s := range strings.Split(v, ".") {
		n, err := strconv.Atoi(s)
		if err != nil {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

// checksum verifies the digest shipped beside bin, at <bin>.sha256
// (FR-002). Present, it must hold this binary's sha256 in sha256sum
// form — hex first, the file's base name after it when anything
// follows — and a mismatch or a malformed file is a failed
// verification, refused with nothing that can bypass it; so is a file
// that can't be read, since a checksum that can't be read can't be
// trusted. Absent, present is false: the binary is unverified, which
// the caller decides about. Nothing from the sidecar is echoed into an
// error — its text is as untrusted as the binary's own output.
func checksum(bin string) (present bool, err error) {
	side, err := os.ReadFile(bin + ".sha256")
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, fmt.Errorf("verify claude %s: %w", bin, err)
	}
	fields := strings.Fields(string(side))
	if len(fields) == 0 || !checksumShape.MatchString(strings.ToLower(fields[0])) {
		return true, fmt.Errorf("verify claude %s: the checksum beside it is malformed", bin)
	}
	if len(fields) > 1 {
		if name := strings.TrimPrefix(fields[1], "*"); name != "" && name != filepath.Base(bin) {
			return true, fmt.Errorf("verify claude %s: the checksum beside it names another file", bin)
		}
	}
	h := sha256.New()
	f, err := os.Open(bin)
	if err != nil {
		return true, fmt.Errorf("verify claude %s: %w", bin, err)
	}
	defer f.Close()
	if _, err := io.Copy(h, f); err != nil {
		return true, fmt.Errorf("verify claude %s: %w", bin, err)
	}
	if got := fmt.Sprintf("%x", h.Sum(nil)); got != strings.ToLower(fields[0]) {
		return true, fmt.Errorf("verify claude %s: the checksum beside it doesn't match the binary", bin)
	}
	return true, nil
}
