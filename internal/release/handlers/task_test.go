package handlers_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/handlers"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// taskRig is rig for a task of its project.
type taskRig struct {
	*rig
	task *taskmodel.Task
	rec  *deliverymodel.Delivery
}

func (r *taskRig) GetByID(_ context.Context, id string) (*taskmodel.Task, error) {
	if id != r.task.ID.Hex() {
		return nil, errx.NotFound("task not found")
	}
	return r.task, nil
}

func (r *taskRig) Get(context.Context, bson.ObjectID) (*deliverymodel.Delivery, error) {
	if r.rec == nil {
		return nil, delivery.ErrNotFound
	}
	return r.rec, nil
}

func (r *taskRig) PullsOf(_ context.Context, rec *deliverymodel.Delivery) ([]release.Pull, error) {
	if rec == nil {
		return nil, nil
	}
	return release.Pulls(rec, nil), nil
}

func (r *taskRig) ApproveTask(_ context.Context, _ bson.ObjectID, sha, key string, wide bool) (*release.State, error) {
	_, err := r.did("approve task", sha, key, strconv.FormatBool(wide))
	return r.st, err
}

func (r *taskRig) HoldPR(_ context.Context, _ bson.ObjectID, repo string, number int, why string) (*deliverymodel.PR, error) {
	_, err := r.did("hold pull", repo, strconv.Itoa(number), why)
	return nil, err
}

func (r *taskRig) ClearPRHold(_ context.Context, _ bson.ObjectID, id string, ofAgent bool) (*deliverymodel.PR, *deliverymodel.PRHold, error) {
	_, err := r.did("clear pull", id, strconv.FormatBool(ofAgent))
	return nil, nil, err
}

func (r *taskRig) do(t *testing.T, method, path string, form url.Values) (code int, html string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	handlers.NewTask(r, r, r).RegisterRoutes(app)
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, resp.Body.Close()) }()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(body)
}

const evil = `<img src=x onerror=alert(1)>`

// newTaskRig: DEMO-1 has commit a (approved, may ship), b (not reviewed) and,
// with a delivery record, c, which production has. Commit d is of another task.
func newTaskRig() (r *taskRig, path string) {
	mk := func(x, key string) model.Commit {
		return model.Commit{SHA: strings.Repeat(x, 40), Title: evil + x, Keys: []string{key}, OnBranch: true}
	}
	l := &model.Line{Repo: "acme/app", Production: "0", Base: "0", ProductionAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), Commits: []model.Commit{mk("a", "DEMO-1"), mk("b", "DEMO-1"), mk("d", "DEMO-2")}}
	st := &release.State{Line: l, Standings: []release.Standing{
		{Commit: &l.Commits[0], Tasks: []string{"DEMO-1"}, Own: []string{"DEMO-1"}, MayShip: true, Approval: &model.Mark{ID: bson.NewObjectID(), Kind: model.KindApproval, SHA: l.Commits[0].SHA}},
		{Commit: &l.Commits[1], Tasks: []string{"DEMO-1"}, Own: []string{"DEMO-1"}, Block: &release.Block{Reason: release.ReasonNoReview, Detail: "no review"}},
		{Commit: &l.Commits[2], Tasks: []string{"DEMO-2"}, Own: []string{"DEMO-2"}},
	}}
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", ProjectID: bson.NewObjectID()}
	task.Questions = []taskmodel.Question{{ID: "Q1", Commits: []string{l.Commits[1].SHA, strings.Repeat("e", 40)}}, {ID: "Q2"}}
	return &taskRig{rig: &rig{st: st}, task: task}, "/tasks/" + task.ID.Hex() + "/release"
}

func TestTaskRow_ShowsTheTasksCommitsAndTheirButtons(t *testing.T) {
	r, path := newTaskRig()
	r.rec = &deliverymodel.Delivery{Commits: []deliverymodel.Commit{
		{Repo: "Acme/App", SHA: strings.Repeat("c", 40), Title: "older", OnDefault: true, At: r.st.Line.ProductionAt.Add(-time.Hour)},
		{Repo: "acme/app", SHA: strings.Repeat("f", 40), Title: "after the deploy", OnDefault: true, At: r.st.Line.ProductionAt.Add(time.Hour)},
		{Repo: "acme/app", SHA: strings.Repeat("9", 40), Title: "on a branch", At: r.st.Line.ProductionAt.Add(-time.Hour)},
	}}
	code, html := r.do(t, "GET", path, nil)
	require.Equal(t, 200, code)
	assert.Contains(t, html, "MAY SHIP")
	assert.Contains(t, html, "Withdraw approval")
	assert.Contains(t, html, "NOT REVIEWED")
	assert.Equal(t, 1, strings.Count(html, `value="approval"`), "only the held commit has Approve")
	assert.NotContains(t, html, "dddddddd", "a commit of another task")
	assert.Contains(t, html, "1 commit, <code>cccccccc</code> older")
	assert.Contains(t, html, "/projects/"+r.task.ProjectID.Hex()+"#release")
	assert.NotContains(t, html, "<img")

	l := r.st.Line
	for name, change := range map[string]func(){"a failed read": func() { l.Problem = "no access" }, "too many commits": func() { l.Problem, l.Total = "", model.MaxCommits+1 }, "a deploy that is being read": func() { l.Total, l.Base = 3, "1" }} {
		change()
		_, html = r.do(t, "GET", path, nil)
		assert.NotContains(t, html, "LIVE", name)
	}
}

func TestTaskRow_NothingToShowIsAHiddenPlace(t *testing.T) {
	r, path := newTaskRig()
	r.task.Key = "DEMO-7"
	_, html := r.do(t, "GET", path, nil)
	assert.Contains(t, html, `id="task-release"`)
	assert.Contains(t, html, " hidden")
	r.st = &release.State{}
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, " hidden", "a project without a release line")
}

func TestTask_MarksFromTheTaskPage(t *testing.T) {
	r, path := newTaskRig()
	b := strings.Repeat("b", 40)
	code, _ := r.do(t, "POST", path+"/marks", url.Values{"kind": {"approval"}, "sha": {b}, "covers": {"task"}})
	require.Equal(t, 200, code)
	code, _ = r.do(t, "POST", path+"/marks", url.Values{"kind": {"hold"}, "sha": {b}, "reason": {"count first"}})
	require.Equal(t, 200, code)
	code, _ = r.do(t, "POST", path+"/marks/m1/clear", nil)
	require.Equal(t, 200, code)
	assert.Equal(t, []string{"approve task " + b + " DEMO-1 true", "hold " + b + " count first", "clear m1"}, r.calls)

	code, _ = r.do(t, "POST", path+"/marks", url.Values{"kind": {"hold"}, "sha": {b}})
	assert.Equal(t, 422, code, "a hold needs its reason")
	code, _ = r.do(t, "POST", path+"/marks", url.Values{"kind": {"ship"}, "sha": {b}})
	assert.Equal(t, 422, code)
	code, _ = r.do(t, "POST", "/tasks/"+bson.NewObjectID().Hex()+"/release/marks", url.Values{"kind": {"approval"}, "sha": {b}})
	assert.Equal(t, 404, code)
	assert.Len(t, r.calls, 4)
	for _, covers := range []string{"", "all"} { // a page from before the field
		code, _ = r.do(t, "POST", path+"/marks", url.Values{"kind": {"approval"}, "sha": {b}, "covers": {covers}})
		assert.Equal(t, 409, code)
	}
	assert.Len(t, r.calls, 4)
}

// With q the answer is the list inside the question, so the row is not drawn into it.
func TestTask_CommitsOfAQuestion(t *testing.T) {
	r, path := newTaskRig()
	code, html := r.do(t, "GET", path+"?q=Q1", nil)
	require.Equal(t, 200, code)
	assert.Contains(t, html, `id="q-release-`+r.task.ID.Hex()+`-Q1"`)
	assert.NotContains(t, html, `id="task-release"`)
	assert.Contains(t, html, "NOT WAITING", "the commit that is not after production")
	assert.NotContains(t, html, "aaaaaaaa", "a commit the question does not name")

	code, html = r.do(t, "POST", path+"/marks", url.Values{"kind": {"approval"}, "sha": {strings.Repeat("b", 40)}, "q": {"Q1"}, "covers": {"commit"}})
	require.Equal(t, 200, code)
	assert.Contains(t, html, `id="q-release-`)
	for _, q := range []string{"Q2", "Q9"} {
		code, _ = r.do(t, http.MethodPost, path+"/marks", url.Values{"kind": {"approval"}, "sha": {strings.Repeat("b", 40)}, "q": {q}})
		assert.Equal(t, 404, code, q)
	}
	assert.Len(t, r.calls, 1)
}

// With many commits the first few are in sight, and a change is said aloud.
func TestTaskRow_FoldsTheRestAndSaysWhatItDid(t *testing.T) {
	r, path := newTaskRig()
	for range 4 {
		r.st.Standings = append(r.st.Standings, r.st.Standings[0])
	}
	code, html := r.do(t, "GET", path, nil)
	require.Equal(t, 200, code)
	assert.Contains(t, html, `id="task-release-more"`)
	assert.Contains(t, html, "more commits")
	assert.NotContains(t, html, "release-said")
	_, html = r.do(t, "POST", path+"/marks", url.Values{"kind": {"hold"}, "sha": {"aaaaaaaa"}, "reason": {"count the rows"}})
	assert.Contains(t, html, `<p id="release-said" hx-swap-oob="innerHTML">The commit is on hold.</p>`)
}

func TestTask_OpenPullRequests(t *testing.T) {
	r, path := newTaskRig()
	r.st.Standings = nil
	pr := deliverymodel.PR{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: strings.Repeat("c", 40), Title: "<b>x</b>", URL: "https://github.com/acme/app/pull/7"}
	r.rec = &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{pr}}
	_, html := r.do(t, "GET", path, nil)
	assert.Contains(t, html, "PR OPEN")
	assert.Contains(t, html, "app #7")
	assert.Contains(t, html, "&lt;b&gt;x&lt;/b&gt;")
	assert.Contains(t, html, path+"/pulls/holds")

	code, html := r.do(t, "POST", path+"/pulls/holds", url.Values{"repo": {"acme/app"}, "number": {"7"}, "reason": {"count the rows"}})
	assert.Equal(t, 200, code)
	assert.Contains(t, html, "The pull request is on hold.")
	code, _ = r.do(t, "POST", path+"/pulls/holds", url.Values{"number": {"x"}})
	assert.Equal(t, 422, code)

	r.rec.PRs[0].Branch = "fix-it" // iamhero does not merge it: nothing to hold
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "a person merges it on GitHub")
	assert.NotContains(t, html, "hold it")
	assert.NotContains(t, html, path+"/pulls/holds")
	r.rec.PRs[0].Branch = "hero/OTHER-1" // merged for a task of another project, which alone can hold it
	for _, checks := range [][]deliverymodel.PRCheck{nil, {{Name: "lint", Conclusion: "failure"}}} {
		r.rec.PRs[0].Checks = checks
		_, html = r.do(t, "GET", path, nil)
		assert.Contains(t, html, `href="/t/OTHER-1"`)
		assert.NotContains(t, html, "hold it</summary>")
		assert.NotContains(t, html, path+"/pulls/holds")
	}
	r.rec.PRs[0].Checks, r.rec.PRs[0].Branch = nil, "hero/DEMO-2" // of the same project: this page can
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, path+"/pulls/holds")
	assert.NotContains(t, html, "To hold it, open")
	r.rec.PRs[0].Branch = "hero/DEMO-1"

	id := bson.NewObjectID()
	r.rec.PRs[0].AddHold(&deliverymodel.PRHold{ID: id, Reason: "count the rows"})
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "ON HOLD")
	assert.Contains(t, html, "on hold: count the rows")
	assert.NotContains(t, html, "hold it")
	code, _ = r.do(t, "POST", path+"/pulls/holds/"+id.Hex()+"/clear", nil)
	assert.Equal(t, 200, code)
	assert.Equal(t, []string{"hold pull acme/app 7 count the rows", "clear pull " + id.Hex() + " false"}, r.calls)
}

func (r *taskRig) AskBuild(_ context.Context, _ bson.ObjectID, repo string, number int, sha string) error {
	_, err := r.did("build", repo, strconv.Itoa(number), sha)
	return err
}
