package view

import (
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	viewmocks "iamhero.dev/internal/task/handlers/view/mocks"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// commitDesk is one task's questions and release state behind the mocks of the services, and
// what was written to them.
type commitDesk struct {
	t        *model.Task
	st       *release.State
	approved []string
	answers  int
	fail     string // the sha whose approval fails
	unread   bool   // the release state cannot be read
	said     string // the last comment
}

// handler is the question routes over mocks of the desk's services.
func (d *commitDesk) handler(t *testing.T) *QuestionHandler {
	t.Helper()
	id := d.t.ID.Hex()
	desk, comments, releases := mocks.NewQuestionDesk(t), mocks.NewCommentService(t), viewmocks.NewReleases(t)
	comments.EXPECT().CreateTyped(mock.Anything, id, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _, body, _ string) (*model.Comment, error) {
		d.said = body
		return &model.Comment{}, nil
	}).Maybe()
	desk.EXPECT().AnswerQuestion(mock.Anything, id, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _, qid, answer string, accept bool) (*model.Task, *model.Question, error) {
			d.answers++
			q := d.t.Question(qid)
			if q.Answer = answer; accept {
				q.Answer = q.Recommended
			}
			return d.t, q, nil
		}).Maybe()
	releases.EXPECT().Candidate(mock.Anything, d.t.ProjectID).RunAndReturn(func(context.Context, bson.ObjectID) (*release.State, error) {
		if d.unread {
			return nil, errors.New("mongo is down")
		}
		return d.st, nil
	}).Maybe()
	releases.EXPECT().Approve(mock.Anything, d.t.ProjectID, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _ bson.ObjectID, sha, reason string) (*releasemodel.Mark, error) {
			if sha == d.fail {
				return nil, errx.Validation("not after production")
			}
			d.approved = append(d.approved, sha[:1]+" "+reason)
			return &releasemodel.Mark{}, nil
		}).Maybe()
	return NewQuestionHandler(oneTask(t, d.t), desk, comments, releases, zap.NewNop())
}

// newCommitDesk: Q1 asks for a (approved already), b, c and x (shipped by now).
func newCommitDesk() *commitDesk {
	full := func(x string) string { return strings.Repeat(x, 40) }
	st := &release.State{Line: &releasemodel.Line{}}
	for _, x := range []string{"a", "b", "c"} {
		st.Standings = append(st.Standings, release.Standing{Commit: &releasemodel.Commit{SHA: full(x)}, Block: &release.Block{Reason: release.ReasonNoReview}})
	}
	st.Standings[0].Approval = &releasemodel.Mark{ID: bson.NewObjectID(), Kind: releasemodel.KindApproval, SHA: full("a")}
	return &commitDesk{st: st, t: &model.Task{ID: bson.NewObjectID(), ProjectID: bson.NewObjectID(), Key: "DEMO-1", Questions: []model.Question{
		{ID: "Q1", Text: "Ship them?", Recommended: "Approve all", Commits: []string{full("a"), full("b"), full("c"), full("x")}},
		{ID: "Q2", Text: "Blue?", Recommended: "Yes"},
	}}}
}

// yes is the accept form of a page that offered these commits (a letter each).
func yes(shown string) url.Values { return withShown(url.Values{"accept": {"1"}}, shown) }

func withShown(form url.Values, shown string) url.Values {
	for _, x := range strings.Split(shown, "") {
		form.Add("commit", strings.Repeat(x, 40))
	}
	return form
}

func (d *commitDesk) post(t *testing.T, qid string, form url.Values) int {
	t.Helper()
	code, _ := d.do(t, "POST", "/"+qid+"/answer", form)
	return code
}

func (d *commitDesk) do(t *testing.T, method, path string, form url.Values) (code int, html string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	d.handler(t).RegisterRoutes(app)
	req := httptest.NewRequest(method, "/tasks/"+d.t.ID.Hex()+"/questions"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(body)
}

func TestAnswer_AYesApprovesTheWaitingCommits(t *testing.T) {
	for _, form := range []url.Values{yes("bc"), withShown(url.Values{"answer": {"Approve all 4"}}, "bc"), withShown(url.Values{"answer": {" approve. "}}, "bc")} {
		d := newCommitDesk()
		require.Equal(t, 200, d.post(t, "Q1", form))
		assert.Equal(t, []string{"b approved in the answer to DEMO-1 Q1", "c approved in the answer to DEMO-1 Q1"}, d.approved)
		assert.Equal(t, 1, d.answers)
		assert.Contains(t, d.said, "Approved for release: aaaaaaaa, bbbbbbbb, cccccccc.")
	}
}

// What was sent back or is on hold needs its own button.
func TestAnswer_LeavesOutSentBackAndHeld(t *testing.T) {
	d := newCommitDesk()
	d.st.Standings[1].Block.Reason = release.ReasonBack
	require.Equal(t, 200, d.post(t, "Q1", yes("c")))
	assert.Equal(t, []string{"c approved in the answer to DEMO-1 Q1"}, d.approved)
	assert.Contains(t, d.said, "Not approved, sent back or on hold: bbbbbbbb.")

	d = newCommitDesk()
	d.st.Standings = d.st.Standings[1:]
	d.st.Standings[0].Block.Reason, d.st.Standings[1].Hold = release.ReasonBack, &releasemodel.Mark{}
	assert.Equal(t, 409, d.post(t, "Q1", url.Values{"accept": {"1"}}))
	assert.Zero(t, d.answers)
}

// A yes stands for the commits the page showed: when others wait by now, also as
// many as before, nothing is approved and the owner looks again.
func TestAnswer_AYesStandsOnlyForWhatWasShown(t *testing.T) {
	back := &release.Block{Reason: release.ReasonBack}
	for name, tc := range map[string]struct {
		form url.Values
		set  func(st []release.Standing)
	}{
		"one more waits":             {form: yes("c")},
		"typed, one more waits":      {form: withShown(url.Values{"answer": {"approve"}}, "c")},
		"nothing was shown":          {form: url.Values{"accept": {"1"}}},
		"one was sent back":          {form: yes("bc"), set: func(st []release.Standing) { st[1].Block = back }},
		"another one, as many":       {form: yes("b"), set: func(st []release.Standing) { st[1].Block = back }},
		"a commit of something else": {form: yes("bcd")},
	} {
		t.Run(name, func(t *testing.T) {
			d := newCommitDesk()
			if tc.set != nil {
				tc.set(d.st.Standings)
			}
			code, said := d.do(t, "POST", "/Q1/answer", tc.form)
			assert.Equal(t, 409, code)
			assert.Contains(t, said, "nothing was approved")
			assert.Contains(t, said, "confirm again")
			assert.Empty(t, d.approved)
			assert.Zero(t, d.answers)
		})
	}
}

func TestAnswer_ApprovedOrShippedMeanwhileIsNoReasonToAskAgain(t *testing.T) {
	d := newCommitDesk()
	require.Equal(t, 200, d.post(t, "Q1", yes("abcx")))
	assert.Len(t, d.approved, 2, "b and c")
}

func TestAnswer_ACommitThatNothingHoldsGetsNoApproval(t *testing.T) {
	for _, form := range []url.Values{yes("c"), withShown(url.Values{"answer": {"approve"}}, "bc")} {
		d := newCommitDesk()
		d.st.Standings[1].Block, d.st.Standings[1].MayShip = nil, true
		_, html := d.do(t, "GET", "", nil)
		assert.Contains(t, html, "APPROVE 1 COMMIT")
		assert.Contains(t, html, "No approval is needed for 1 of them")
		assert.NotContains(t, html, "It leaves out")
		require.Equal(t, 200, d.post(t, "Q1", form))
		assert.Equal(t, []string{"c approved in the answer to DEMO-1 Q1"}, d.approved)
		assert.Contains(t, d.said, "No approval needed, nothing holds them: bbbbbbbb.")
		assert.NotContains(t, d.said, "sent back")
	}
}

func TestQuestions_ShowTheCommitsAndTheButton(t *testing.T) {
	d := newCommitDesk()
	_, html := d.do(t, "GET", "", nil)
	for _, want := range []string{"aaaaaaaa", "bbbbbbbb", "cccccccc", "NOT REVIEWED", "NOT WAITING", "APPROVE 2 COMMITS", "hx-confirm", "Blue?"} {
		assert.Contains(t, html, want)
	}
	field := func(x string) string { return `name="commit" value="` + strings.Repeat(x, 40) + `"` }
	assert.Equal(t, 2, strings.Count(html, field("b")), "both forms say what a yes stands for")
	assert.Equal(t, 2, strings.Count(html, field("c")))
	assert.NotContains(t, html, field("a"), "approved already")
	d.st.Standings[1].Block.Reason = release.ReasonBack
	_, html = d.do(t, "GET", "", nil)
	assert.NotContains(t, html, field("b"))
	assert.Contains(t, html, "APPROVE 1 COMMIT")
	assert.Contains(t, html, "It leaves out 1 that you decide above")

	d.unread = true
	code, html := d.do(t, "GET", "", nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, html, "could not be read")
	assert.Contains(t, html, "Blue?", "the other question is still there")
	assert.NotContains(t, html, "ccept the recommendation for Q1", "no button")
	assert.Contains(t, html, "Accept the recommendation for Q2")
}

func TestAnswer_OtherWordsAndOtherQuestionsApproveNothing(t *testing.T) {
	for _, text := range []string{"do not approve", "approve all 3", "approve b only", "yes"} {
		d := newCommitDesk()
		require.Equal(t, 200, d.post(t, "Q1", url.Values{"answer": {text}}))
		assert.Empty(t, d.approved, text)
	}
	d := newCommitDesk()
	require.Equal(t, 200, d.post(t, "Q2", url.Values{"accept": {"1"}}))
	assert.Empty(t, d.approved)
}

func TestAnswer_FailedApprovalLeavesTheQuestionOpen(t *testing.T) {
	d := newCommitDesk()
	d.fail = strings.Repeat("c", 40)
	assert.Equal(t, 409, d.post(t, "Q1", yes("bc")))
	assert.Zero(t, d.answers)
	_, said := d.do(t, "POST", "/Q1/answer", yes("bc"))
	assert.Contains(t, said, "bbbbbbbb got the approval, cccccccc did not")

	d = newCommitDesk()
	d.st.Standings = nil
	assert.Equal(t, 409, d.post(t, "Q1", yes("bc")), "all of them shipped")
	assert.Zero(t, d.answers)
}
