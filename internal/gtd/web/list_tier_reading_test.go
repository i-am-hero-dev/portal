package web

import (
	"context"
	"io"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/gtd"
	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// savedPerspective is a storage with one perspective.
type savedPerspective struct {
	fakePerspectives
	p *gtd.Perspective
}

func (s savedPerspective) FindByID(context.Context, bson.ObjectID) (*gtd.Perspective, error) {
	return s.p, nil
}

// readingApp serves the lists of project DEMO (two tasks, one with the stored
// tier "contract") and of project OTHER, whose tiers are known.
type readingApp struct {
	app         *fiber.App
	demo, other *projectmodel.Project
	saved       *gtd.Perspective
	tiers       *scopedTiers
}

func newReadingApp(t *testing.T) *readingApp {
	t.Helper()
	demo := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO", Name: "Demo"}
	other := &projectmodel.Project{ID: bson.NewObjectID(), Key: "OTHER", Name: "Other"}
	stored := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: demo.ID, Key: "DEMO-1", Title: "has a tier", Status: "todo"}
	plain := &taskmodel.Task{ID: bson.NewObjectID(), ProjectID: demo.ID, Key: "DEMO-2", Title: "has none", Status: "todo"}
	a := &readingApp{demo: demo, other: other, saved: &gtd.Perspective{ID: bson.NewObjectID(), Name: "Contracts", Filter: gtd.Filter{View: gtd.ViewAll, Tier: "contract"}}}
	a.tiers = &scopedTiers{names: []string{"fix"}, reading: []bson.ObjectID{demo.ID}, fakeTiers: fakeTiers{
		stored.ID: {Reading: true, Effective: tasktier.Effective{Applies: true, Names: []string{"contract"}}},
		plain.ID:  {Reading: true, Effective: tasktier.Effective{Applies: true}},
	}}
	g, err := gtd.New(fakeTasks{tasks: []*taskmodel.Task{stored, plain}}, fakeProjects{projects: []*projectmodel.Project{demo, other}}, savedPerspective{p: a.saved}, fakeHolds{}, zap.NewNop())
	require.NoError(t, err)
	h := New(g, linkTasks{}, fakeProjectsByID{fakeProjects{projects: []*projectmodel.Project{demo, other}}}, nil, nil, zap.NewNop(), WithTierViews(a.tiers))
	a.app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	a.app.Use(func(c fiber.Ctx) error {
		c.SetContext(tenant.Set(c.Context(), "t1"))
		return c.Next()
	})
	h.RegisterRoutes(a.app)
	return a
}

const readingNote = `data-testid="tier-reading"`

// A saved tier filter opens while the tier file of its project is read: the
// list says so, keeps the tasks that have the tier stored and wakes when the
// file was read. Then it is an ordinary list.
func TestTierReading_SavedFilterOpens(t *testing.T) {
	a := newReadingApp(t)
	path := "/perspectives/" + a.saved.ID.Hex()
	code, body := get(t, a.app, path)
	require.Equal(t, 200, code, body)
	assert.Contains(t, body, readingNote)
	assert.Contains(t, body, "The tier file of DEMO is being read")
	assert.Contains(t, body, "DEMO-1")
	assert.NotContains(t, body, "DEMO-2")
	assert.Contains(t, body, path+"?tier=unknown")
	assert.Contains(t, body, ">contract 1<", "the chip of the filter in use")
	assert.Contains(t, body, "tiers-changed-"+a.demo.ID.Hex()+" from:body")

	a.tiers.names, a.tiers.reading = []string{"fix", "contract"}, nil
	code, body = get(t, a.app, path)
	require.Equal(t, 200, code)
	assert.NotContains(t, body, readingNote)
	assert.NotContains(t, body, "tiers-changed-"+a.demo.ID.Hex())
	assert.Contains(t, body, "DEMO-1")
}

// The read can end without the saved name: the file has other tiers, or it
// cannot be read and no tier is known at all. The perspective still opens, says
// so, and every link of the page works; a link with a wrong name does not.
func TestTierReading_SavedTierThatNoProjectHas(t *testing.T) {
	a := newReadingApp(t)
	path := "/perspectives/" + a.saved.ID.Hex()
	for _, names := range [][]string{{"fix"}, nil} {
		a.tiers.names, a.tiers.reading = names, nil
		for _, q := range []string{"", "?q=tier", "?tier=contract&unclaimed=true"} {
			code, body := get(t, a.app, path+q)
			require.Equal(t, 200, code, body)
			assert.Contains(t, body, `data-testid="tier-gone"`)
			assert.Contains(t, body, `has the tier "contract" now`)
			assert.Contains(t, body, "DELETE PERSPECTIVE")
			assert.NotContains(t, body, readingNote)
		}
		code, _ := get(t, a.app, path+"?tier=other")
		assert.Equal(t, 422, code)
		code, body := get(t, a.app, path+"?tier=")
		assert.Equal(t, 200, code)
		assert.NotContains(t, body, `data-testid="tier-gone"`)
	}
	a.saved.Filter.View = gtd.ViewFlagged // nothing listed: "clear" must drop the saved tier
	_, body := get(t, a.app, path)
	assert.Contains(t, body, `href="`+path+`?tier=" class="text-[var(--t-orange-text)]`)
}

// The note is only for a list that may miss tasks; what cannot be a tier name
// is refused all the same.
func TestTierReading_WhenTheNoteShows(t *testing.T) {
	a := newReadingApp(t)
	for path, want := range map[string]struct {
		code int
		note bool
	}{
		"/all":                {200, false},
		"/all?tier=unknown":   {200, false},
		"/all?tier=fix":       {200, true}, // known in OTHER, DEMO may have it too
		"/all?tier=contract":  {200, true},
		"/flagged?tier=other": {200, true}, // no task in the view, nobody knows the name
		"/flagged?tier=fix":   {200, false},
		"/all?tier=contract&project=" + a.other.ID.Hex(): {422, false},
		"/all?tier=contract&project=" + a.demo.ID.Hex():  {200, true},
		"/all?tier=" + url.QueryEscape("<b>x</b>"):       {422, false},
	} {
		code, body := get(t, a.app, path)
		assert.Equal(t, want.code, code, path)
		assert.Equal(t, want.note, strings.Contains(body, readingNote), path)
	}
	a.tiers.reading = nil
	code, body := get(t, a.app, "/all?tier=other")
	assert.Equal(t, 422, code, "no file is being read: the name is wrong")
	assert.Contains(t, body, "allowed: fix, unknown")
}

// A filter is not saved with a name that may turn out to be no tier.
func TestTierReading_SaveWaits(t *testing.T) {
	a := newReadingApp(t)
	req := httptest.NewRequest("POST", "/perspectives", strings.NewReader(url.Values{"name": {"x"}, "view": {"all"}, "filter": {"tier=contract"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, 422, resp.StatusCode)
	assert.Contains(t, string(body), "the tier file of DEMO is being read")
}

func TestProjectKeys(t *testing.T) {
	ps := make([]*projectmodel.Project, 0, 5)
	for _, k := range []string{"A", "B", "C", "D", "E"} {
		ps = append(ps, &projectmodel.Project{Key: k})
	}
	assert.Equal(t, "A", projectKeys(ps[:1]))
	assert.Equal(t, "A, B, C", projectKeys(ps[:3]))
	assert.Equal(t, "A, B, C and 2 more", projectKeys(ps))
}
