package handlers_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/handlers"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

// rig answers for one project and records the changes.
type rig struct {
	p     *projectmodel.Project
	st    *release.State
	calls []string
}

func (r *rig) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != r.p.ID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return r.p, nil
}

func (r *rig) Candidate(context.Context, bson.ObjectID) (*release.State, error) { return r.st, nil }

func (r *rig) did(what ...string) (*model.Mark, error) {
	r.calls = append(r.calls, strings.Join(what, " "))
	if what[len(what)-1] == "" {
		return nil, errx.Validation("say why")
	}
	return &model.Mark{}, nil
}

func (r *rig) Hold(_ context.Context, _ bson.ObjectID, sha, why string) (*model.Mark, error) {
	return r.did("hold", sha, why)
}

func (r *rig) Approve(_ context.Context, _ bson.ObjectID, sha, why string) (*model.Mark, error) {
	return r.did("approve", sha, why)
}

func (r *rig) Clear(_ context.Context, _ bson.ObjectID, id string) (*model.Mark, error) {
	return r.did("clear", id)
}

func (r *rig) SetChecksFrom(_ context.Context, _ bson.ObjectID, names []string, from string) ([]string, error) {
	_, err := r.did("checks", strings.Join(names, "|"), from)
	return names, err
}

func (r *rig) do(t *testing.T, method, path string, form url.Values) (code int, html string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	handlers.NewCard(r, r).RegisterRoutes(app)
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(body)
}

func newRig(title string) (r *rig, path string) {
	a := model.Commit{SHA: strings.Repeat("a", 40), Title: "feat: list (DEMO-1)", Keys: []string{"DEMO-1"}, URL: "https://github.com/acme/app/commit/a", OnBranch: true}
	b := model.Commit{SHA: strings.Repeat("b", 40), Title: title, URL: "javascript:alert(1)", OnBranch: true}
	l := &model.Line{Production: "0", Base: "0", ProductionAt: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC), Branch: "main", Total: 2, Commits: []model.Commit{a, b}, Checks: []string{"tests"}}
	r = &rig{p: &projectmodel.Project{ID: bson.NewObjectID()}, st: &release.State{
		Line: l, Answer: release.Answer{Candidate: &l.Commits[0], Blocked: &release.Block{Reason: release.ReasonHold, Commit: &l.Commits[1], Detail: title}},
		Marks: []model.Mark{
			{ID: bson.NewObjectID(), Kind: model.KindHold, SHA: b.SHA, Reason: title, ByName: title},
			{ID: bson.NewObjectID(), Kind: model.KindApproval, SHA: a.SHA, Reason: "read by me"},
		},
	}}
	return r, "/projects/" + r.p.ID.Hex() + "/release"
}

func TestCard_Shows(t *testing.T) {
	r, path := newRig("chore: tidy")
	code, html := r.do(t, http.MethodGet, path, nil)
	assert.Equal(t, 200, code)
	for _, want := range []string{"READY", "aaaaaaaa", "bbbbbbbb", `href="/t/DEMO-1"`, "MAY SHIP", "HOLD", "APPROVED", "read by me", "2 commits after it on main", "required checks: tests"} {
		assert.Contains(t, html, want)
	}
	assert.Equal(t, 2, strings.Count(html, "/clear\""), "a hold and an approval")
	assert.Contains(t, html, "/marks/"+r.st.Marks[0].ID.Hex()+"/clear")
}

func TestCard_HiddenBeforeTheFirstMarker(t *testing.T) {
	r, path := newRig("x")
	r.st = &release.State{Answer: release.Judge(&release.Facts{})}
	code, html := r.do(t, http.MethodGet, path, nil)
	assert.Equal(t, 200, code)
	assert.Contains(t, html, "hidden")
	assert.Contains(t, html, "release-changed-"+r.p.ID.Hex(), "it appears by itself")
	assert.NotContains(t, html, "<section")
}

func TestCard_EscapesAgentText(t *testing.T) {
	r, path := newRig(`"><img src=x onerror=alert(1)>`)
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, "<img")
	assert.NotContains(t, html, "javascript:")
}

func TestCard_Changes(t *testing.T) {
	r, path := newRig("x")
	for _, c := range []struct {
		path string
		form url.Values
		code int
		call string
	}{
		{"/marks", url.Values{"kind": {"hold"}, "sha": {"b1"}, "reason": {"count"}}, 200, "hold b1 count"},
		{"/marks", url.Values{"kind": {"approval"}, "sha": {"b1"}, "reason": {"seen"}}, 200, "approve b1 seen"},
		{"/marks", url.Values{"kind": {"hold"}, "sha": {"b1"}}, 422, "hold b1 "},
		{"/marks", url.Values{"kind": {"ship"}, "sha": {"b1"}, "reason": {"x"}}, 422, ""},
		{"/marks/h1/clear", nil, 200, "clear h1"},
		{"/checks", url.Values{"checks": {"tests\nlint"}, "from": {"pull_request"}}, 200, "checks tests|lint pull_request"},
	} {
		r.calls = nil
		code, _ := r.do(t, http.MethodPost, path+c.path, c.form)
		assert.Equal(t, c.code, code, c.call)
		assert.Equal(t, c.call, strings.Join(r.calls, ","))
	}
	r.calls = nil
	for _, id := range []string{"nope", bson.NewObjectID().Hex()} {
		code, _ := r.do(t, http.MethodPost, "/projects/"+id+"/release/marks", url.Values{"kind": {"hold"}, "sha": {"b1"}, "reason": {"x"}})
		assert.Equal(t, 404, code)
	}
	assert.Empty(t, r.calls)
}

func TestCard_OffersAnOldBlockingCommit(t *testing.T) {
	r, path := newRig("x")
	old := r.st.Line.Commits[0]
	for i := range 60 {
		r.st.Line.Commits = append(r.st.Line.Commits, model.Commit{SHA: fmt.Sprintf("%040x", i), Title: "t"})
	}
	r.st.Answer = release.Answer{Blocked: &release.Block{Reason: release.ReasonNoReview, Commit: &old}}
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, `<option value="`+old.SHA+`" selected>`)
}

// What is not known is said once, and nothing is "held".
func TestCard_ProductionNotReadYet(t *testing.T) {
	r, path := newRig("x")
	r.st.Line.Base, r.st.Line.Problem = "other", "GitHub could not be read"
	r.st.Marks, r.st.Answer = nil, release.Judge(&release.Facts{Line: r.st.Line})
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "NOT KNOWN")
	assert.Equal(t, 1, strings.Count(html, "GitHub could not be read"))
	assert.NotContains(t, html, ">held by<")
}

// A refresh gives the focus back by id: every link of the card has one of its own.
func TestCard_LinksHaveTheirOwnIDs(t *testing.T) {
	r, path := newRig("fix: DEMO-1 again DEMO-1")
	r.st.Line.Commits[1].Keys = []string{"DEMO-1"}
	_, html := r.do(t, http.MethodGet, path, nil)
	seen := map[string]bool{}
	for _, a := range strings.Split(html, "<a ")[1:] {
		tag, _, _ := strings.Cut(a, ">")
		require.Contains(t, tag, `id="release-`, tag)
		id := strings.Split(tag, `"`)[1]
		assert.False(t, seen[id], id)
		seen[id] = true
	}
	assert.Greater(t, len(seen), 3)
}

// Every state without a candidate says what comes next, and the refresh button can get the focus back.
func TestCard_UnknownSaysWhatComesNext(t *testing.T) {
	r, path := newRig("x")
	for want, change := range map[string]func(*model.Line){
		"tried again within the hour": func(l *model.Line) { l.Base, l.Problem = "1", "GitHub answered 502" },
		"takes a few seconds":         func(l *model.Line) { l.Base = "1" },
		"Deploy a commit of that":     func(l *model.Line) { l.OffBranch = true },
		"Check them by hand":          func(l *model.Line) { l.Total = model.MaxCommits + 1 },
	} {
		l := *r.st.Line
		change(&l)
		st := r.st
		r.st = &release.State{Line: &l, Answer: release.Judge(&release.Facts{Line: &l})}
		_, html := r.do(t, http.MethodGet, path, nil)
		assert.Contains(t, html, want)
		assert.Contains(t, html, `id="fresh-btn-project-release"`)
		r.st = st
	}
	r.st.Answer.Blocked.Reason = release.ReasonNotGreen
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "run it again on GitHub")
}

// What holds the rest comes with the next step; a change says what it did.
func TestCard_SaysWhatToDoAndWhatWasDone(t *testing.T) {
	r, path := newRig("x")
	for reason, want := range map[release.Reason]string{
		release.ReasonHold: "Clear the hold below", release.ReasonNoTask: "an ok review of a Codex session made on this commit",
		release.ReasonNoReview: "your approval below", release.ReasonBack: "a new ok review", release.ReasonNotGreen: "Set the required checks below",
	} {
		r.st.Answer.Blocked.Reason, r.st.Line.Checks = reason, nil
		r.st.Answer.Blocked.Commit.FilesRead = true
		_, html := r.do(t, http.MethodGet, path, nil)
		assert.Contains(t, html, want)
		assert.NotContains(t, html, "release-said")
	}
	_, html := r.do(t, http.MethodPost, path+"/marks", url.Values{"kind": {"approval"}, "sha": {"b1"}, "reason": {"seen"}})
	assert.Contains(t, html, `<p id="release-said" hx-swap-oob="innerHTML">The commit is approved.</p>`)
}

func TestCard_FoldsManyMarks(t *testing.T) {
	r, path := newRig("x")
	r.st.Marks = nil
	for i := range 60 {
		r.st.Marks = append(r.st.Marks, model.Mark{ID: bson.NewObjectID(), Kind: model.KindApproval, SHA: strings.Repeat("a", 40), Reason: "read"})
		r.st.Marks[i].At = time.Date(2026, 12, 20, 0, i, 0, 0, time.UTC)
	}
	r.st.Marks = append(r.st.Marks, model.Mark{ID: bson.NewObjectID(), Kind: model.KindHold, SHA: strings.Repeat("b", 40), Reason: "wait"})
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.Equal(t, 50, strings.Count(html, "/clear\""))
	assert.Contains(t, html, "56 more holds and approvals")
	assert.Less(t, strings.Index(html, "wait"), strings.Index(html, "56 more"), "a hold is never folded behind approvals")
	// Many newer holds do not fold the one that keeps the rest.
	for range 8 {
		r.st.Marks = append(r.st.Marks, model.Mark{ID: bson.NewObjectID(), Kind: model.KindHold, SHA: strings.Repeat("c", 40), Reason: "other", At: time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)})
	}
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Less(t, strings.Index(html, "wait"), strings.Index(html, "other"))
}

// Before the files of a commit are read nobody needs to do anything.
func TestCard_ACommitThatIsNotReadYet(t *testing.T) {
	r, path := newRig("x")
	r.st.Answer.Blocked.Reason = release.ReasonNoTask
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "looked at again within the hour")
	assert.NotContains(t, html, "If none can be had, approve it below")
}

func TestCard_NamesACommitOfTexts(t *testing.T) {
	r, path := newTaskRig()
	r.st.Line.Commits[1].TextOnly = true
	_, html := r.do(t, "GET", path, nil)
	assert.Equal(t, 1, strings.Count(html, ">TEXT ONLY<"))
}

// The last tag and the newest deploy are named with their links; without them
// there is no row.
func TestCard_TagAndDeploy(t *testing.T) {
	r, path := newRig("chore: tidy")
	_, html := r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, `id="release-tag"`)
	assert.NotContains(t, html, "release-deploy-log")
	r.st.Tag = &model.Step{Name: model.StepTag, SHA: strings.Repeat("d", 40), URL: "https://github.com/acme/app/tree/release/dd"}
	r.st.Deploy = &model.Step{Name: model.StepDeploy, SHA: strings.Repeat("c", 40), Failed: true, URL: "https://github.com/acme/app/runs/1"}
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "release/dddddddd")
	assert.Contains(t, html, `href="https://github.com/acme/app/tree/release/dd"`)
	assert.NotContains(t, html, "NOT TAGGED")
	assert.NotContains(t, html, "No deploy result yet")
	assert.Contains(t, html, "FAILED")
	assert.Contains(t, html, "not started again by itself")
	assert.Contains(t, html, "cccccccc")
	assert.Contains(t, html, `href="https://github.com/acme/app/runs/1"`)
	r.st.Tag.SHA, r.st.Tag.At = r.st.Line.Commits[0].SHA, r.st.Deploy.At.Add(time.Minute)
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "No deploy result yet")
	r.st.Tag.Failed, r.st.Tag.URL, r.st.Deploy.Failed = true, "", false
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "NOT TAGGED")
	assert.Contains(t, html, "tried again by itself")
	may := r.st.Answer.Candidate
	r.st.Answer.Candidate = nil
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.Contains(t, html, "NOT TAGGED")
	assert.NotContains(t, html, "tried again by itself")
	assert.Contains(t, html, "its tag is not tried again")
	r.st.Answer.Candidate = may
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, "No deploy result yet")
	assert.NotContains(t, html, `id="release-tag"`)
	assert.Contains(t, html, "RELEASED")

	// No deploy step: the check before it failed.
	r.st.Tag.Failed, r.st.Tag.URL = false, "https://github.com/acme/app/tree/release/aa"
	r.st.Deploy = nil
	r.st.DeployCheck = &model.Step{Name: model.StepDeployCheck, SHA: r.st.Tag.SHA, At: r.st.Tag.At.Add(time.Minute), Failed: true, URL: "https://github.com/acme/app/runs/2"}
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, "NOT TAGGED")
	assert.NotContains(t, html, "tried again by itself")
	assert.NotContains(t, html, "No deploy result yet")
	assert.Contains(t, html, "FAILED")
	assert.Contains(t, html, "failed, so nothing was deployed")
	assert.Contains(t, html, "not started again by itself: run it again")
	assert.Contains(t, html, `href="https://github.com/acme/app/runs/2"`)
	assert.Contains(t, html, `id="release-tag" href="https://github.com/acme/app/tree/release/aa"`)
	// It passed when run again: its deploy has no result yet.
	r.st.DeployCheck.Failed = false
	_, html = r.do(t, http.MethodGet, path, nil)
	assert.NotContains(t, html, "NOT TAGGED")
	assert.NotContains(t, html, "failed, so nothing was deployed")
	assert.Contains(t, html, "No deploy result yet")
}
