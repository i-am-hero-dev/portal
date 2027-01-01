package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	deliverymodel "iamhero.dev/internal/delivery/model"
	mcpmocks "iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/release"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// rrCodex is the key of Codex sessions, whose calls name no session.
const rrCodex = "cdx"

// codexSessions reports these sessions, as the runner does for Codex.
func (r *rrRig) codexSessions(ids ...string) {
	list := eventmocks.NewSessionList(r.t)
	rows := make([]eventmodel.SessionRow, len(ids))
	for i, id := range ids {
		rows[i] = eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id}}
		list.EXPECT().GetSession(mock.Anything, id).Return(&rows[i], nil).Maybe()
	}
	list.EXPECT().GetSession(mock.Anything, mock.Anything).Return(nil, agentevent.ErrSessionNotFound).Maybe()
	list.EXPECT().ListSessions(mock.Anything).Return(rows, nil).Maybe()
	r.cfg.Sessions, r.cfg.SessionMessages = list, mcpmocks.NewSessionMessenger(r.t)
	r.caller.ID = rrCodex
}

func rrReport(author string, shas ...string) *taskmodel.Comment {
	report := &taskmodel.Report{State: taskmodel.ReportReadyForReview}
	for _, sha := range shas {
		report.Commits = append(report.Commits, taskmodel.CommitRef{SHA: sha})
	}
	return &taskmodel.Comment{ID: bson.NewObjectID(), AuthorID: author, Report: report}
}

// An ok counts when iamhero knows the session that gives it: it is refused from the session
// that did the work, by either form of its id, and a back is not.
func TestReviewTask_TheAuthorsOwnOK(t *testing.T) {
	author := rrReport(rrCodex+"#codex-0199-ab", rrSHA)
	for name, tc := range map[string]struct {
		session, verdict string
		refused, note    string
	}{
		"the author, bare id":   {session: "0199-ab", verdict: "ok", refused: "your session worked on WORK-1"},
		"the author, full id":   {session: "codex-0199-ab", verdict: "ok", refused: "your session worked on WORK-1"},
		"the author sends back": {session: "0199-ab", verdict: "back"},
		"another of the key":    {session: "s-codex-2", verdict: "ok"},
		"no id":                 {verdict: "ok", note: "$CODEX_THREAD_ID"},
		"an id nobody reported": {session: "0199-zz", verdict: "ok", note: "does not know session 0199-zz"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.codexSessions("codex-0199-ab", "s-codex-2")
			r.said = []*taskmodel.Comment{author}
			args := rrVerdict(tc.verdict, map[string]any{"session_id": tc.session})
			if tc.verdict == "back" {
				args["points"] = []map[string]any{rrPoint("blocker", "wrong")}
			}
			if tc.refused == "" {
				r.stores()
			}
			if tc.verdict == "back" {
				r.updates(r.work, rrToWork, nil)
			}
			r.serve()
			if tc.refused != "" {
				assert.Contains(t, r.refused("review_task", args), tc.refused)
				assert.Empty(t, r.stored)
				return
			}
			out := r.must("review_task", args)
			require.Len(t, r.stored, 1)
			assert.Equal(t, tc.note != "", r.stored[0].ReviewerUnknown, out)
			if tc.note != "" {
				assert.Contains(t, out, "does not count for release_candidate")
				assert.Contains(t, out, tc.note)
			}
		})
	}
}

// A session that named only its key worked on the task, so the ok of a session of that key
// counts only when the hand-overs show that every commit it accepts is the work of others.
func TestReviewTask_ANamelessClaimOfTheKey(t *testing.T) {
	const author = "tok-author#s-1"
	first, unread := strings.Repeat("d", 40), strings.Repeat("9", 40)
	handed := []*taskmodel.Comment{rrReport(author, first, rrSHA, unread)}
	for name, tc := range map[string]struct {
		whole        bool
		said         []*taskmodel.Comment
		sha, verdict string
		doubt        string // "" = the verdict is of a known reviewer
	}{
		"every commit was handed over": {true, handed, rrSHA, "ok", ""},
		"one was not":                  {true, []*taskmodel.Comment{rrReport(author, rrSHA)}, rrSHA, "ok", "no hand-over shows that commit " + first[:8]},
		"the start is not known":       {false, handed, rrSHA, "ok", "not all commits of pull request #7"},
		"a commit that was not read":   {true, handed, unread, "ok", "commit 99999999 is not a commit of the task among those read"},
		"the key handed one over":      {true, []*taskmodel.Comment{rrReport(author, first, rrSHA), rrReport(rrCodex, rrSHA)}, rrSHA, "ok", "a session with your key worked on WORK-1"},
		// else the back would end the round and take the key off the authors
		"a back, whatever was handed over": {true, handed, rrSHA, "back", "this verdict is no ok"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRoundRig(t)
			r.codexSessions("s-codex-2")
			r.work.Claim = nil
			r.work.ClaimStarts = []taskmodel.ClaimStart{{ByID: rrCodex, At: utc.Now()}}
			r.said = tc.said
			rec := &deliverymodel.Delivery{
				Commits: []deliverymodel.Commit{{Repo: "acme/app", SHA: first, Start: tc.whole}, {Repo: "acme/app", SHA: rrSHA, Prev: first}},
				PRs:     []deliverymodel.PR{rrPR(7, rrSHA, "")},
			}
			rrOwn(r.deliveries(rec))
			id := r.holds(tc.sha, "s-codex-2")
			r.stores()
			r.ends(id)
			r.namesCommit(tc.sha)
			args := rrVerdict(tc.verdict, map[string]any{"review_id": id, "session_id": "s-codex-2"})
			if tc.verdict == "back" {
				args["points"] = []map[string]any{rrPoint("blocker", "wrong")}
				r.updates(r.work, rrToWork, nil)
			}
			out := r.serve(r.releases(&release.State{Line: rrLine()})).must("review_task", args)
			assert.Equal(t, tc.doubt != "", r.stored[0].ReviewerUnknown, out)
			if tc.verdict == "ok" {
				assert.Contains(t, out, tc.doubt)
			}
		})
	}
}
