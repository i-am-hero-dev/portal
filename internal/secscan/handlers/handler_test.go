package handlers

import (
	"context"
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
	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/service"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

const evil = `<script>alert(1)</script>`

var projectID = bson.NewObjectID()

type projects struct{}

func (projects) GetByID(_ context.Context, id string) (*projectmodel.Project, error) {
	if id != projectID.Hex() {
		return nil, errx.NotFound("project not found")
	}
	return &projectmodel.Project{ID: projectID, Key: "DEMO", Name: "Demo " + evil}, nil
}

// store is the part of the storage that the pages use.
type store struct {
	secscan.Store
	secscan.Reads
	scan   model.Scan
	found  []model.Finding
	passed []string
}

func (s *store) Get(context.Context, bson.ObjectID) (*model.Scan, error) { c := s.scan; return &c, nil }

func (s *store) Findings(_ context.Context, _ bson.ObjectID, limit int) ([]model.Finding, int, error) {
	return s.found, len(s.found) + limit, nil
}

func (s *store) SetInterval(_ context.Context, _ bson.ObjectID, version, days int, models bool) error {
	if version != s.scan.Version {
		return secscan.ErrChanged
	}
	s.scan.Version, s.scan.EveryDays, s.scan.Models = version+1, days, models
	return nil
}

func (s *store) Pass(_ context.Context, _ bson.ObjectID, repo, from, to string) error {
	s.passed = append(s.passed, repo+" "+from[:1]+" "+to[:1])
	return nil
}

func (s *store) PassRead(ctx context.Context, id bson.ObjectID, repo, from, to string) error {
	return s.Pass(ctx, id, "model "+repo, from, to)
}

func do(t *testing.T, s *store, method, path string, form url.Values) (int, string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.Status(errx.HTTPStatus(err)).SendString(err.Error()) }})
	(&Handler{Scans: &service.Settings{Store: s, Reads: s, Changed: func(context.Context, bson.ObjectID) {}}, Projects: projects{}, Ready: true, CanAsk: true}).RegisterRoutes(app)
	req := httptest.NewRequest(method, "/projects/"+projectID.Hex()+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", fiber.MIMEApplicationForm)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close() //nolint:errcheck // a test
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(raw)
}

func TestSettings_Save(t *testing.T) {
	s := &store{}
	_, html := do(t, s, http.MethodGet, "/settings/security-scan", nil)
	assert.Contains(t, html, `id="scan-days"`)
	assert.NotContains(t, html, evil)
	save := func(days, version string) string {
		code, html := do(t, s, http.MethodPost, "/settings/security-scan", url.Values{"days": {days}, "version": {version}})
		assert.Equal(t, http.StatusOK, code)
		return html
	}
	assert.Contains(t, save("7", "0"), "every 7 days")
	assert.Equal(t, 7, s.scan.EveryDays)
	assert.Contains(t, save("3", "0"), "changed meanwhile")
	for _, bad := range []string{"0", "-1", "91", "seven", "1.5", evil} {
		html = save(bad, "1")
		assert.Contains(t, html, "Enter 1 to 90 days", bad)
		assert.Contains(t, html, `aria-invalid="true"`, bad)
		assert.NotContains(t, html, evil)
	}
	assert.Equal(t, 7, s.scan.EveryDays)
	assert.Contains(t, save("", "1"), "Saved · off")
	assert.Zero(t, s.scan.EveryDays)
	code, _ := do(t, s, http.MethodPost, "/settings/security-scan", url.Values{"days": {"7"}})
	assert.Equal(t, http.StatusUnprocessableEntity, code, "no version")
}

func TestCard_States(t *testing.T) {
	s := &store{}
	card := func() string {
		code, html := do(t, s, http.MethodGet, "/security-scan", nil)
		assert.Equal(t, http.StatusOK, code)
		return html
	}
	assert.Contains(t, card(), " hidden", "never turned on: it can still appear")
	assert.Contains(t, card(), "scan-changed-"+projectID.Hex())

	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	s.scan = model.Scan{Version: 1, EveryDays: 7, Repos: []model.Checkpoint{{Repo: "acme/shop", SHA: a}}}
	assert.Contains(t, card(), ">WAITING<")
	s.scan.Last = &model.Result{StartedAt: at, EndedAt: at, Repos: 1, Commits: 2}
	assert.Contains(t, card(), ">COMPLETE<")
	assert.Contains(t, card(), "2 new commits · 1 repo · 0 findings")
	assert.Contains(t, card(), "2026-01-09 03:00 UTC · every 7 days")

	s.scan.Last.Problems = []model.Problem{{Repo: "acme/shop", Why: "too large " + evil, From: a, Head: b}, {Repo: "acme/site", Why: "failed"}}
	s.found = []model.Finding{{Repo: "acme/shop", SHA: b, Rule: "exec", Path: "a b/" + evil + "#x.go", Line: 7, FoundAt: at}}
	html := card()
	assert.Contains(t, html, "NOT COMPLETE")
	assert.NotContains(t, html, evil)
	assert.Contains(t, html, "/compare/"+a+"..."+b)
	assert.Contains(t, html, "/acme/shop/blob/"+b+"/a%20b/")
	assert.Contains(t, html, "%23x.go#L7")
	assert.Contains(t, html, "the newest 1 of 51")
	assert.Equal(t, 1, strings.Count(html, "I looked, go on</button>"), "only where reading again does not help")

	s.scan.Repos[0].SHA = b
	assert.NotContains(t, card(), "I looked, go on</button>", "the repo stands elsewhere by now")
	s.scan.Repos[0].SHA = a
	s.found[0].Path = "backup/***.go"
	assert.Contains(t, card(), `href="https://github.com/acme/shop/commit/`+b+`"`)
	s.scan.Last.Problems[0].Passed = true
	assert.NotContains(t, card(), "I looked, go on</button>")
	s.scan.EveryDays = 0
	assert.Contains(t, card(), ">OFF<")
}

func TestPass(t *testing.T) {
	s := &store{scan: model.Scan{Version: 1, EveryDays: 7}}
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	code, html := do(t, s, http.MethodPost, "/security-scan/pass", url.Values{"repo": {"acme/shop"}, "from": {a}, "head": {b}})
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, html, `id="scan-said"`)
	assert.Equal(t, []string{"acme/shop a b"}, s.passed)
	for _, bad := range []url.Values{{}, {"repo": {"acme/shop"}, "from": {a}}, {"repo": {"acme/shop"}, "from": {a}, "head": {"main"}}} {
		code, _ = do(t, s, http.MethodPost, "/security-scan/pass", bad)
		assert.Equal(t, http.StatusUnprocessableEntity, code)
	}
	assert.Len(t, s.passed, 1)
	code, _ = do(t, s, http.MethodPost, "/security-scan/pass", url.Values{"repo": {"acme/shop"}, "from": {a}, "head": {b}, "by": {"model"}})
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "model acme/shop a b", s.passed[1])
}

func TestSettings_TheModel(t *testing.T) {
	s := &store{}
	_, html := do(t, s, http.MethodGet, "/settings/security-scan", nil)
	assert.Contains(t, html, `name="models"`)
	assert.NotContains(t, html, `value="on" checked`, "off until somebody turns it on")
	_, html = do(t, s, http.MethodPost, "/settings/security-scan", url.Values{"days": {"7"}, "version": {"0"}, "models": {"on"}})
	assert.Contains(t, html, "every 7 days, with a model")
	assert.Contains(t, html, `value="on" checked`)
	assert.True(t, s.scan.Models)
	_, html = do(t, s, http.MethodPost, "/settings/security-scan", url.Values{"days": {"99"}, "version": {"1"}})
	assert.NotContains(t, html, `value="on" checked`, "what was chosen stays beside an error")
	assert.Contains(t, html, `aria-invalid="true"`)
	assert.True(t, s.scan.Models)
	do(t, s, http.MethodPost, "/settings/security-scan", url.Values{"days": {"7"}, "version": {"1"}})
	assert.False(t, s.scan.Models)
}

func TestCard_TheModel(t *testing.T) {
	a, b, at := strings.Repeat("a", 40), strings.Repeat("b", 40), time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	read := &model.ReadResult{Commits: 3, Found: 1, USD: 0.426, Problems: []model.Problem{{Repo: "acme/shop", Why: "too large " + evil, From: a, Head: b}}}
	s := &store{scan: model.Scan{Version: 1, EveryDays: 7, Models: true, ReadRepos: []model.Checkpoint{{Repo: "acme/shop", SHA: a}}, Last: &model.Result{StartedAt: at, EndedAt: at}}}
	card := func() string { _, html := do(t, s, http.MethodGet, "/security-scan", nil); return html }
	assert.Contains(t, card(), "a model reads from the one after it")
	assert.Contains(t, card(), ">COMPLETE<")
	s.scan.Last.Read = read
	s.found = []model.Finding{{Repo: "acme/shop", SHA: b, Rule: "model-injection", Path: "a.go", Line: 7, FoundAt: at, Model: "claude-sonnet-5-6", Note: "a name starts a program " + evil}}
	html := card()
	assert.Contains(t, html, "NOT COMPLETE")
	assert.Contains(t, html, "3 commits read · 1 finding · $0.43")
	assert.Contains(t, html, "text from outside becomes a command")
	assert.Contains(t, html, "a name starts a program")
	assert.Contains(t, html, "claude-sonnet-5-6")
	assert.NotContains(t, html, evil)
	assert.Contains(t, html, `name="by" value="model"`)
	assert.Contains(t, html, "I looked, go on: acme/shop, model")
	s.scan.Repos, s.scan.ReadRepos = s.scan.ReadRepos, nil
	assert.NotContains(t, card(), "I looked, go on</button>", "the checkpoint of the rules does not count")
	s.scan.Models = false
	assert.Contains(t, card(), ">COMPLETE<")
	assert.NotContains(t, card(), "too large &lt;")
}
