package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

// Per-site refusal tests for nameguard: every write whose text comes
// from outside the code (agent-drafted replies, supervisor prose, epic
// titles and notes) refuses with ErrNamed before anything posts when
// its repo is a guarded org. Only addComment and PostFields had them
// (PR #396).

// postDrafts must refuse a reply whose body names the tool before any
// reply posts, and a reply without the name still posts.
func TestPostDraftsRefusesToolNameInGuardedOrgs(t *testing.T) {
	gh := &fakeThreads{}
	d := newTestDispatcher(t, "refuse")
	d.ghMutate = gh.mutate
	replies := []Reply{{Thread: "PRRT_1", LastComment: "C1", Body: "fixed by gh-hud"}}
	threads := []reviewThread{{ID: "PRRT_1", Comments: []threadComment{{ID: "C1"}}}}
	posted, moved, errs := d.postDrafts(context.Background(), "unbound-force/app", replies, threads)
	if len(posted) != 0 || moved != 0 || len(errs) != 1 || !strings.Contains(errs[0], nameguard.ErrNamed.Error()) {
		t.Fatalf("posted %v moved %d errs %v, want the refusal alone", posted, moved, errs)
	}
	if n := len(gh.replies()); n != 0 {
		t.Errorf("posted %d replies, want none", n)
	}
	replies[0].Body = "Fixed: the map keeps the hot path short."
	posted, moved, errs = d.postDrafts(context.Background(), "unbound-force/app", replies, threads)
	if len(posted) != 1 || moved != 0 || len(errs) != 0 {
		t.Fatalf("posted %v moved %d errs %v, want the clean reply posted", posted, moved, errs)
	}
	if n := len(gh.replies()); n != 1 {
		t.Errorf("posted %d replies, want one", n)
	}
}

// putStatusComment must refuse a progress comment that names the tool,
// and a comment without the name still updates.
func TestPutStatusCommentRefusesToolNameInGuardedOrgs(t *testing.T) {
	w := &fakeWrites{}
	d := newTestDispatcher(t, "refuse")
	d.ghQuery, d.ghMutate = w.query, w.mutate
	if _, err := d.putStatusComment(context.Background(), "unbound-force/app#100", "C_1", "progress: 2 done, tracked by gh-hud"); !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("err %v, want the name refusal", err)
	}
	if made := w.made(); len(made) != 0 {
		t.Errorf("wrote %v, want nothing", made)
	}
	id, err := d.putStatusComment(context.Background(), "unbound-force/app#100", "C_1", "progress: 2 done, 1 to go")
	if err != nil || id != "C_1" {
		t.Fatalf("id %q err %v, want the comment updated", id, err)
	}
	if made := w.made(); len(made) != 1 || !strings.HasPrefix(made[0], "updateIssueComment ") {
		t.Errorf("wrote %v, want one update", made)
	}
}

// FinishEpic must refuse to post a summary that names the tool, and a
// summary without the name still posts and closes the epic.
func TestFinishEpicRefusesToolNameInGuardedOrgs(t *testing.T) {
	w := &fakeWrites{}
	d := newTestDispatcher(t, "refuse")
	d.ghQuery, d.ghMutate = w.query, w.mutate
	now := time.Now()
	d.mu.Lock()
	d.epics = append(d.epics, epic.Epic{Ref: "unbound-force/app#100", Title: "The epic", State: epic.StateApproved,
		ApprovedPlan: "p1",
		Plan:         &epic.Plan{ID: "p1", Nodes: []epic.Node{{Ref: "unbound-force/app#101", Title: "first", State: epic.NodeDone}}},
		Complete:     &now, Summary: "All pieces done, tracked by gh-hud"})
	d.mu.Unlock()
	if err := d.FinishEpic("unbound-force/app#100", ""); !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("err %v, want the name refusal", err)
	}
	if made := w.made(); len(made) != 0 {
		t.Errorf("wrote %v, want nothing: the summary must not post", made)
	}
	d.mu.Lock()
	d.epics[0].Summary = "All pieces done."
	d.mu.Unlock()
	if err := d.FinishEpic("unbound-force/app#100", ""); err != nil {
		t.Fatal(err)
	}
	if made := w.made(); len(made) != 2 || !strings.HasPrefix(made[0], "addComment ") || !strings.HasPrefix(made[1], "closeIssue ") {
		t.Errorf("wrote %v, want the summary then the close", made)
	}
}

// dropPiece must refuse a drop whose reason names the tool, and a drop
// without the name still comments and closes the piece.
func TestDropPieceRefusesToolNameInGuardedOrgs(t *testing.T) {
	w := &fakeWrites{}
	d := newTestDispatcher(t, "refuse")
	d.ghQuery, d.ghMutate = w.query, w.mutate
	r := epic.Replan{Kind: epic.ReplanDrop, Piece: "unbound-force/app#2", Why: "the flag was removed by gh-hud"}
	if _, err := d.dropPiece(context.Background(), "unbound-force/app#100", r); !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("err %v, want the name refusal", err)
	}
	if made := w.made(); len(made) != 0 {
		t.Errorf("wrote %v, want nothing: the piece must stay open", made)
	}
	r.Why = "the flag was already removed in #9."
	msg, err := d.dropPiece(context.Background(), "unbound-force/app#100", r)
	if err != nil || !strings.Contains(msg, "closed unbound-force/app#2") {
		t.Fatalf("msg %q err %v, want the drop to go through", msg, err)
	}
	if made := w.made(); len(made) != 2 || !strings.HasPrefix(made[0], "addComment ") || !strings.HasPrefix(made[1], "closeIssue ") {
		t.Errorf("wrote %v, want the comment then the close", made)
	}
}

// openFollowUp must refuse a follow-up whose title or body names the
// tool, and one without the name still opens and links as a sub-issue.
func TestOpenFollowUpRefusesToolNameInGuardedOrgs(t *testing.T) {
	w := &fakeWrites{}
	d := newTestDispatcher(t, "refuse")
	d.ghQuery, d.ghMutate = w.query, w.mutate
	r := epic.Replan{Kind: epic.ReplanFollowUp, Piece: "unbound-force/app#2", Title: "remove the gh-hud flag", Why: "the flag is stale"}
	if _, _, err := d.openFollowUp(context.Background(), "unbound-force/app#100", r); !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("err %v, want the name refusal", err)
	}
	if made := w.made(); len(made) != 0 {
		t.Errorf("wrote %v, want nothing: no issue may open", made)
	}
	r.Title = "remove the stale flag"
	ref, msg, err := d.openFollowUp(context.Background(), "unbound-force/app#100", r)
	if err != nil || ref != "unbound-force/app#77" || !strings.Contains(msg, "opened unbound-force/app#77") {
		t.Fatalf("ref %q msg %q err %v, want the follow-up opened", ref, msg, err)
	}
	if made := w.made(); len(made) != 2 || !strings.HasPrefix(made[0], "createIssue ") || !strings.HasPrefix(made[1], "addSubIssue ") {
		t.Errorf("wrote %v, want the issue then the sub-issue link", made)
	}
}

// approveChoreGH must refuse before the bot command runs: without the
// refusal the command would fail for want of a bot token (errBotToken),
// a different error than the one asserted here.
func TestApproveChoreRefusesToolNameInGuardedOrgs(t *testing.T) {
	k := choreKind{body: "approved by gh-hud"}
	it := model.Item{Repo: "unbound-force/website", Num: 3, HeadOID: "deadbeef"}
	if err := approveChoreGH(context.Background(), k, it); !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("err %v, want the name refusal before any command runs", err)
	}
}

// validateTexts must refuse a supervisor comment that names the tool,
// and a comment without the name passes.
func TestValidateTextsRefusesToolNameInGuardedOrgs(t *testing.T) {
	a := CaseAction{Repo: "unbound-force/website", Comment: "re-ran the checks with gh-hud"}
	if err := a.validateTexts(); !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("err %v, want the name refusal", err)
	}
	a.Comment = "re-ran the checks by hand"
	if err := a.validateTexts(); err != nil {
		t.Fatalf("clean comment: %v", err)
	}
}
