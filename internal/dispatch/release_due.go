package dispatch

// release_due cases (#550, slice 2 of #548). The hub's Releases watcher
// reads how much unreleased work each repo in ship's repos.yaml holds and
// repos.yaml's rules for when that makes a release due
// (releases.Repo.Due). Each due repo opens a release_due case, unless:
//
//   - a release run is going for it;
//   - you snoozed it (SnoozeRelease), for a while or until its next
//     release;
//   - an enrolled epic in the repo is still open: that work is how the
//     release gets wrapped up.
//
// The case is tied to the repo's latest release, not its head: new
// commits don't reopen it, a release closes it.
//
// The supervisor answers with an escalation, which orders nothing. Its
// summary says to release now (with a release action carrying the tag),
// or what to wrap up first. The release action is a client's to show as
// Cut Release…, which opens the release sheet with that tag: the hub
// never runs it (ExecuteCaseAction refuses it), so a release still takes
// every check passing and your confirmation there.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/mod/semver"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/releases"
)

const (
	// CaseReleaseDue is a repo whose release is due.
	CaseReleaseDue CaseKind = "release_due"

	releaseSnoozesName = "release-snoozes.json"
	// MaxSnoozeDays is the longest a release can be snoozed for, in days.
	MaxSnoozeDays = 90
	// maxSnooze is the longest a release can be snoozed for.
	maxSnooze = MaxSnoozeDays * 24 * time.Hour
)

// ErrReleaseAction refuses running a release action as a case action: a
// release is cut from the release sheet, after its checks and your go.
var ErrReleaseAction = errors.New("a release is cut from Cut Release…, and its wrap-up started from Wrap Up First…, by you; a case action does neither")

// ReleaseSource is where release_due cases come from: the hub's Releases
// watcher.
type ReleaseSource interface {
	Snapshot() releases.Snapshot
}

// SetReleases sets where release_due cases come from; nil turns them off.
// They show from the next refresh.
func (d *Dispatcher) SetReleases(src ReleaseSource) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.relSrc = src
}

// releaseCase is a due repo as its case holds it.
type releaseCase struct {
	Repo     string
	Latest   string
	Ahead    int
	Why      string
	Next     string // the tag the commits call for
	Pending  releases.Pending
	Compare  string   // the compare page
	Subjects []string // the unreleased commits' subjects, oldest first
}

// ReleaseSnooze holds a repo's release_due case.
type ReleaseSnooze struct {
	Repo string `json:"repo"`
	// Until is when it ends; zero means at the repo's next release.
	Until time.Time `json:"until,omitzero"`
	// Latest is the release it was snoozed at: a newer one ends it.
	Latest string `json:"latest"`
}

// holds reports whether the snooze holds a case at latest and now.
func (s ReleaseSnooze) holds(latest string, now time.Time) bool {
	if s.Latest != latest {
		return false
	}
	return s.Until.IsZero() || now.Before(s.Until)
}

// releaseCasesLocked are the due repos, by case id, as the snoozes file
// holds them. Caller holds d.mu.
func (d *Dispatcher) releaseCasesLocked(now time.Time) map[string]releaseCase {
	if d.relSrc == nil {
		return nil
	}
	snaps, _ := d.releaseSnoozesLocked()
	return d.releaseCasesWithLocked(snaps, now)
}

// releaseCasesWithLocked are the due repos, by case id, with snaps held.
// Caller holds d.mu and has checked d.relSrc.
func (d *Dispatcher) releaseCasesWithLocked(snaps map[string]ReleaseSnooze, now time.Time) map[string]releaseCase {
	out := map[string]releaseCase{}
	for _, r := range d.relSrc.Snapshot().Repos {
		due, why := releases.Due(r, now)
		if !due {
			continue
		}
		if r.LastRun != nil && r.LastRun.Status != "completed" {
			continue
		}
		if s, ok := snaps[r.Repo]; ok && s.holds(r.Latest, now) {
			continue
		}
		if d.openEpicInLocked(r.Repo) {
			continue
		}
		out[caseID(CaseReleaseDue, r.Repo, r.Latest)] = releaseCase{
			Repo: r.Repo, Latest: r.Latest, Ahead: r.Ahead, Why: why, Pending: r.Pending,
			Next: releases.NextTagFor(r.Latest, r.Pending), Compare: r.CompareURL, Subjects: r.Subjects(),
		}
	}
	return out
}

// openEpicInLocked reports whether an enrolled epic in repo is still
// open. Caller holds d.mu.
func (d *Dispatcher) openEpicInLocked(repo string) bool {
	return slices.ContainsFunc(d.epics, func(e epic.Epic) bool {
		r, _, _ := strings.Cut(e.Ref, "#")
		return r == repo && e.State != epic.StateClosed
	})
}

// releaseCaseFacts are a release_due case's facts: its latest release.
func releaseCaseFacts(rc releaseCase) CaseFacts {
	return CaseFacts{Stamp: rc.Latest}
}

// ---------------------------------------------------------------------------
// snoozes

func (d *Dispatcher) releaseSnoozesPath() string {
	return filepath.Join(d.o().StateDir, releaseSnoozesName)
}

// snoozesRead is one read of the snoozes file.
type snoozesRead struct {
	snaps map[string]ReleaseSnooze // never nil
	// err is why the file holds nothing: nil when it read and parsed, or
	// isn't there.
	err error
	// data is the file's bytes when they don't parse; nil when err is a
	// file that's there but couldn't be read.
	data []byte
}

// readReleaseSnoozes reads the snoozes file at path. It touches no
// dispatcher state, so it runs without d.mu.
func readReleaseSnoozes(path string) snoozesRead {
	r := snoozesRead{snaps: map[string]ReleaseSnooze{}}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.err = err
		}
		return r
	}
	var list []ReleaseSnooze
	if err := json.Unmarshal(data, &list); err != nil {
		r.err, r.data = err, data
		return r
	}
	for _, s := range list {
		r.snaps[s.Repo] = s
	}
	return r
}

// unreadable is the error a snooze mustn't write over: a file that's there
// but couldn't be read. One that doesn't parse is kept in .bad instead.
func (r snoozesRead) unreadable() error {
	if r.err != nil && r.data == nil {
		return r.err
	}
	return nil
}

// releaseSnoozesLocked reads the snoozes. No file means none; one that
// can't be read or parsed also holds nothing, and the log says so. One
// that doesn't parse is copied to release-snoozes.json.bad first, since
// the next snooze replaces it. The error is a file that's there but
// couldn't be read, which a snooze mustn't write over. Caller holds d.mu.
func (d *Dispatcher) releaseSnoozesLocked() (map[string]ReleaseSnooze, error) {
	r := readReleaseSnoozes(d.releaseSnoozesPath())
	if d.noteSnoozesLocked(r) {
		reportSnoozesBad(d.logger(), d.releaseSnoozesPath(), r)
	}
	return r.snaps, r.unreadable()
}

// noteSnoozesLocked records how the snoozes last read and reports whether
// that is news to log: every refresh reads them, so a reason is logged
// once until it changes. Caller holds d.mu.
func (d *Dispatcher) noteSnoozesLocked(r snoozesRead) bool {
	if r.err == nil {
		d.snoozesBad = ""
		return false
	}
	if d.snoozesBad == r.err.Error() {
		return false
	}
	d.snoozesBad = r.err.Error()
	return true
}

// reportSnoozesBad logs why the snoozes at path can't be read. A file that
// doesn't parse is kept in release-snoozes.json.bad, as state.json's is,
// so the next snooze doesn't lose the snoozes in it for good. It needs no
// lock.
func reportSnoozesBad(logf func(format string, args ...any), path string, r snoozesRead) {
	if r.data == nil {
		logf("release snoozes: can't read %s, so none hold and none can be set: %v", path, r.err)
		return
	}
	bad := path + ".bad"
	if !writeAtomic(bad, r.data) {
		logf("release snoozes: %s doesn't parse, so none hold, and it couldn't be copied to %s: %v", path, bad, r.err)
		return
	}
	logf("release snoozes: %s doesn't parse, so none hold; kept a copy in %s: %v", path, bad, r.err)
}

// SnoozeRelease holds repo's release_due case for the duration, or until
// its next release with zero; a negative duration lifts the snooze. Only a
// repo the Releases view lists can be snoozed. It only holds work, so the
// agent token may call it.
//
// The file is read and written under snoozeMu, not d.mu, so a slow disk
// doesn't stall every other dispatcher call (#563); d.mu is held only to
// look at the Releases view and to update the train.
func (d *Dispatcher) SnoozeRelease(repo string, dur time.Duration, now time.Time) (ReleaseSnooze, error) {
	d.snoozeMu.Lock()
	defer d.snoozeMu.Unlock()

	d.mu.Lock()
	if d.relSrc == nil {
		d.mu.Unlock()
		return ReleaseSnooze{}, errors.New("no Releases view on this hub: set [releases] manifest")
	}
	repos := d.relSrc.Snapshot().Repos
	logf, hook := d.logger(), d.snoozeIO
	d.mu.Unlock()

	i := slices.IndexFunc(repos, func(r releases.Repo) bool { return r.Repo == repo })
	if i < 0 {
		return ReleaseSnooze{}, fmt.Errorf("%s isn't a repo ship releases", repo)
	}
	if dur > maxSnooze {
		return ReleaseSnooze{}, fmt.Errorf("a snooze is at most %s", releases.Days(maxSnooze))
	}
	step := func(name string) {
		if hook != nil {
			hook(name)
		}
	}

	path := d.releaseSnoozesPath()
	step("read")
	r := readReleaseSnoozes(path)
	d.mu.Lock()
	news := d.noteSnoozesLocked(r)
	d.mu.Unlock()
	if news {
		reportSnoozesBad(logf, path, r)
	}
	if err := r.unreadable(); err != nil {
		return ReleaseSnooze{}, fmt.Errorf("can't read the snoozes, so a snooze would write over them: %w", err)
	}

	snaps := r.snaps
	for k, s := range snaps { // drop the spent ones
		if !s.holds(latestIn(repos, k), now) {
			delete(snaps, k)
		}
	}
	s := ReleaseSnooze{Repo: repo, Latest: repos[i].Latest}
	switch {
	case dur < 0:
		delete(snaps, repo)
	case dur > 0:
		s.Until = now.Add(dur)
		snaps[repo] = s
	default:
		snaps[repo] = s
	}
	list := make([]ReleaseSnooze, 0, len(snaps))
	for _, v := range snaps {
		list = append(list, v)
	}
	slices.SortFunc(list, func(a, b ReleaseSnooze) int { return strings.Compare(a.Repo, b.Repo) })
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return ReleaseSnooze{}, err
	}
	step("write")
	if !writeAtomic(path, data) {
		return ReleaseSnooze{}, fmt.Errorf("write %s", path)
	}

	// The train takes the snoozes just written rather than reading them
	// back: a refresh between the write and here read the same file.
	d.mu.Lock()
	defer d.mu.Unlock()
	d.snoozesBad = ""
	if d.train != nil && d.relSrc != nil {
		cp := *d.train
		cp.release = d.releaseCasesWithLocked(snaps, now)
		d.train = &cp
	}
	return s, nil
}

// latestIn is repo's latest release in repos, the Releases view.
func latestIn(repos []releases.Repo, repo string) string {
	for _, r := range repos {
		if r.Repo == repo {
			return r.Latest
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// the supervisor's answer

// releaseAnswer is what the supervisor answers a release_due case with.
type releaseAnswer struct {
	Kind    string   `json:"kind"` // release or wrap_up
	Tag     string   `json:"tag"`  // release: the tag to cut
	Issues  []int    `json:"issues"`
	Summary string   `json:"summary"`
	Options []string `json:"options"`
}

// decision checks the answer against the case and turns it into an
// escalation: release carries a release action, wrap_up names the work.
func (a releaseAnswer) decision(c Case, rc releaseCase) (Decision, error) {
	sum := strings.TrimSpace(a.Summary)
	if sum == "" {
		return Decision{}, errors.New("the answer needs a summary")
	}
	// supervisor-answer-FR-002: a summary past the bound is a presentation
	// problem, not a malformed answer, so it clips — marker inside the 300 —
	// instead of refusing, the same deal checkDecision gives an escalate
	// summary. Both branches compose dec.Summary from the clipped sum, and
	// decision hands that Decision back by value: the clipped text needs no
	// other channel. Every other bound — options, tag, wrap_up issues,
	// kind — still refuses.
	if s, clipped := clipSummary(sum); clipped {
		sum = s
	}
	// The options bound keeps its long-standing refusal text — the tests
	// quote it — even though the summary half of the message can no longer
	// trigger it.
	if len(a.Options) > 5 {
		return Decision{}, errors.New("summary over 300 characters or more than 5 options")
	}
	dec := Decision{Case: c.ID, Kind: DecideEscalate, By: supervisorAgentName, Facts: c.CaseFacts, Options: a.Options}
	switch a.Kind {
	case "release":
		tag := strings.TrimSpace(a.Tag)
		if !semver.IsValid(tag) || semver.Canonical(tag) != strings.SplitN(tag, "+", 2)[0] || semver.Compare(tag, rc.Latest) <= 0 {
			return Decision{}, fmt.Errorf("tag %q isn't a vX.Y.Z newer than %s", a.Tag, rc.Latest)
		}
		dec.Summary = "Release " + tag + " now: " + sum
		dec.Actions = []CaseAction{{Kind: CaseActionRelease, Label: "Cut Release " + tag + "…", Repo: rc.Repo, Tag: tag}}
	case "wrap_up":
		if len(a.Issues) == 0 || len(a.Issues) > maxActionPRs {
			return Decision{}, fmt.Errorf("wrap_up names 1 to %d open issues", maxActionPRs)
		}
		refs := make([]string, len(a.Issues))
		for i, n := range a.Issues {
			if n <= 0 {
				return Decision{}, errors.New("wrap_up issues must be positive numbers")
			}
			refs[i] = fmt.Sprintf("#%d", n)
		}
		dec.Summary = "Wrap up " + strings.Join(refs, ", ") + " first, then release: " + sum
		nums := make([]int64, len(a.Issues))
		for i, n := range a.Issues {
			nums[i] = int64(n)
		}
		dec.Actions = []CaseAction{
			{Kind: CaseActionWrapUp, Label: "Wrap Up First…", Repo: rc.Repo, Tag: rc.Next, PRNumbers: nums},
			{Kind: CaseActionRelease, Label: "Cut Release " + rc.Next + " anyway…", Repo: rc.Repo, Tag: rc.Next},
		}
	default:
		return Decision{}, fmt.Errorf("kind %q isn't release or wrap_up", a.Kind)
	}
	for _, act := range dec.Actions {
		if err := act.Validate(nil); err != nil {
			return Decision{}, err
		}
	}
	return dec, nil
}

// runReleaseCase asks the supervisor about a release_due case and files
// its escalation on the case.
func (d *Dispatcher) runReleaseCase(c Case, rc releaseCase) {
	timeout := time.Duration(d.o().Supervisor.TimeoutSecs) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	p := Proposal{ID: proposalID(c, time.Now()), Created: time.Now(), Status: ProposalApplied}
	var dec Decision
	ask := d.releaseAsk
	if ask == nil {
		ask = d.askAgent
	}
	brief := releaseBrief(rc)
	run, err := ask(ctx, supKindRelease, rc.Repo, "gh-hud release: "+rc.Repo, brief, "release-"+shortHash(c.ID), false, func(out []byte) error {
		block, err := agentJSON(out)
		if err != nil {
			return err
		}
		var a releaseAnswer
		if err := json.Unmarshal([]byte(block), &a); err != nil {
			return fmt.Errorf("the json block doesn't parse: %w", err)
		}
		dec, err = a.decision(c, rc)
		return err
	})
	p.Log, p.Usage, p.Harness = run.log, run.usage, run.harness
	if err != nil {
		// supervisor-claude-backend-FR-005: a Claude harness failure
		// waits for the owner; it never falls back, files nothing,
		// and no escalation pretends the run answered.
		var cf *claudeFail
		if errors.As(err, &cf) {
			d.waitSupervisorFailure(c, cf)
			return
		}
		p.NoAnswer, p.Note = true, err.Error()
		dec = Decision{Case: c.ID, Kind: DecideEscalate, By: supervisorAgentName, Facts: c.CaseFacts,
			Summary: noAnswerSummary(err),
			Actions: []CaseAction{{Kind: CaseActionRelease, Label: "Cut Release " + rc.Next + "…", Repo: rc.Repo, Tag: rc.Next}}}
	}
	dec.Decided = time.Now()
	p.Decision = dec

	// 259 US2 #2: a wrap_up answer over a delegated kind convenes the
	// release council before anything files, the same blindness the case
	// kind runs under: each reviewer weighs the release brief and picks
	// between the two actions the answer carries — wrap_up beside the
	// never-delegable release (R-01) — never the supervisor's own
	// answer. A release answer, and the no-answer fallback above, carry
	// no wrap_up action, so neither convenes; the verdict rides the
	// proposal, and the apply waits for the filing below because
	// WrapUpRelease reads the case as filed.
	delegated := false
	if slices.ContainsFunc(dec.Actions, func(a CaseAction) bool { return a.Kind == CaseActionWrapUp }) &&
		d.IsDelegable(string(CaseActionWrapUp)) {
		if verdict, convened := d.conveneCouncil(ctx, d.liveDelegableKinds(), councilConveneInput{
			Kind:    supKindRelease,
			Case:    c,
			Facts:   brief,
			Options: []string{string(CaseActionWrapUp), string(CaseActionRelease)},
		}); convened {
			p.CouncilVerdict = &verdict
			delegated = d.shouldDelegate(string(CaseActionWrapUp), verdict.Kind, verdict.Choice)
		}
	}

	d.mu.Lock()
	delete(d.supRunning, c.ID)
	delete(d.supWaiting, c.ID) // an answer filed: the wait is over
	d.proposals = slices.DeleteFunc(d.proposals, func(o Proposal) bool { return o.Decision.Case == c.ID })
	d.proposals = append(d.proposals, p)
	d.supNotes = append(d.supNotes, fmt.Sprintf("release due for %s: %s", rc.Repo, p.Decision.Summary))
	d.saveProposalsLocked()
	d.resupLocked()
	d.mu.Unlock()

	// The delegated apply (US2 #2, R-05): the council agreed for the
	// wrap_up choice, so the epic opens through the owner's own path —
	// WrapUpRelease, never the generic case-action runner, which refuses
	// release actions. It runs after the filing because it reads the
	// case as filed, and only after the facts re-check holds: the apply
	// spends the council's agreement only while the case still is what
	// the answer was built on (FR-014, below). Success settles the
	// council's apply into the durable log (258 FR-004, FR-007); a
	// refusal fails closed — the proposal stays as filed, Wrap Up
	// First… is still the owner's to tap, the note says why the epic
	// didn't open, and nothing settles.
	if delegated {
		// 259-US4 (T038): the ApplyGuard's whole sequence — the pause
		// check, the re-check every delegated kind shares (delegation.go),
		// never a copy of the comparison here, both caps, the wrap-up,
		// then the ledger spend — runs through the one serialized seam,
		// so of two applies racing in the same second the second waits
		// and sees the first's increments instead of re-spending the
		// last slot. A release landing mid-run is the drift the re-check
		// catches: the latest moved, so the case the council agreed over
		// is already another case's past; the daily cap bounds the repo's
		// spend for the day to five, so a sixth delegated apply refuses
		// the same fail-closed way; and the case cap holds the case to
		// one apply per facts, so the same facts never settle twice — a
		// facts change is what re-enables one more.
		var opened string
		reason, applyErr := d.applyDelegated(c.Repo, c.ID, dec.Facts, func() error {
			ref, werr := d.WrapUpRelease(ctx, c.ID)
			if werr != nil {
				return werr
			}
			opened = ref
			return nil
		})
		d.mu.Lock()
		switch {
		case reason != "":
			d.supNotes = append(d.supNotes, fmt.Sprintf("release due for %s: the council's wrap-up didn't open: %s", rc.Repo, reason))
		case applyErr != nil:
			d.supNotes = append(d.supNotes, fmt.Sprintf("release due for %s: the council's wrap-up didn't open: %v", rc.Repo, applyErr))
		default:
			d.supNotes = append(d.supNotes, fmt.Sprintf("release due for %s: the council's wrap-up opened %s", rc.Repo, opened))
			// Success settles the council's apply into the durable log
			// (258 FR-004, FR-007); the ledgers the seam spent already
			// hold the spend.
			d.recordRuleSettlementLocked(p, c, brief, &dec)
		}
		d.mu.Unlock()
	}
}

// maxBriefCommits is how many unreleased commits a release brief lists.
const maxBriefCommits = 100

// releaseCommits lists the unreleased commits' subjects, newest first. The
// agent can't look them up: no command it may run compares two refs
// (#1167). Their authors wrote them, so they go in <untrusted>.
func releaseCommits(rc releaseCase) string {
	if len(rc.Subjects) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nThe unreleased commits, newest first:\n<untrusted>\n")
	for i, s := range slices.Backward(rc.Subjects) {
		if len(rc.Subjects)-i > maxBriefCommits {
			break
		}
		b.WriteString("- " + clip(strings.NewReplacer("<", "‹", ">", "›").Replace(oneLine(s)), 200) + "\n")
	}
	b.WriteString("</untrusted>\n")
	if more := max(rc.Ahead, len(rc.Subjects)) - min(len(rc.Subjects), maxBriefCommits); more > 0 {
		fmt.Fprintf(&b, "(%d more aren't listed)\n", more)
	}
	return b.String()
}

func releaseBrief(rc releaseCase) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# A release of %s is due\n\n", rc.Repo)
	fmt.Fprintf(&b, "%s's latest release is %s. Since it: %s.\n", rc.Repo, rc.Latest, rc.Why)
	fmt.Fprintf(&b, "Unreleased: %d breaking, %d features, %d fixes, %d commits in all.\n",
		rc.Pending.Breaking, rc.Pending.Feats, rc.Pending.Fixes, rc.Ahead)
	fmt.Fprintf(&b, "The conventional commits call for %s.\n", rc.Next)
	if rc.Compare != "" {
		fmt.Fprintf(&b, "Compare: %s\n", rc.Compare)
	}
	b.WriteString(releaseCommits(rc))
	fmt.Fprintf(&b, `
The owner releases through jflowers/ship. Your answer is shown to the owner,
who decides; nothing you answer releases anything.

## How to look
- The unreleased commits are listed above; gh pr view N -R %[1]s says more
  about the PR one came from.
- gh pr list -R %[1]s and gh issue list -R %[1]s for work in flight: an open
  PR or issue that finishes a feature already half-released, or fixes a bug the
  unreleased commits bring in, is worth waiting for.

## Allowed answers (pick exactly one; end with it in a json block)
1. release now, with the tag (vX.Y.Z, newer than %[2]s; %[3]s unless the
   commits say otherwise):
   {"kind": "release", "tag": "%[3]s", "summary": "<why now>"}
2. wrap up first: the open issues (1 to 5, by number; issues, not PRs: a PR
   lands with the issue it closes) that should be done before the release.
   The owner can turn them into an epic that ends in the release:
   {"kind": "wrap_up", "issues": [12, 15], "summary": "<why they belong in it>"}
`, rc.Repo, rc.Latest, rc.Next)
	return b.String()
}
