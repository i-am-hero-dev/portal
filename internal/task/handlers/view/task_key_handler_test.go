package view_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/handlers/view"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// keyData is the registry plus the tasks of every tenant: tasks[tenant][key]
// is the task id. Membership is members[tenant][user]; a user's personal
// tenant has their own id.
type keyData struct {
	members map[string]map[string]bool
	names   map[string]string
	tasks   map[string]map[string]string
}

func (f *keyData) member(tenantID, userID string) bool {
	return tenantID == userID || f.members[tenantID][userID]
}

// finder is the mock of the registry and of the search over f; the search looks
// only into the tenants userID belongs to, like the real finder.
func (f *keyData) finder(t *testing.T) *mocks.KeyFinder {
	t.Helper()
	m := mocks.NewKeyFinder(t)
	m.EXPECT().IsMember(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, tenantID, userID string) (bool, error) {
		return f.member(tenantID, userID), nil
	}).Maybe()
	m.EXPECT().FindTask(mock.Anything, "alice", mock.Anything).RunAndReturn(func(_ context.Context, userID, key string) ([]task.TenantTask, error) {
		var out []task.TenantTask
		for _, tid := range []string{userID, "shared1", "shared2", "theirs"} {
			if !f.member(tid, userID) {
				continue
			}
			if id, has := f.tasks[tid][key]; has {
				out = append(out, task.TenantTask{TenantID: tid, TenantName: f.names[tid], TaskID: id, Title: "Title in " + tid})
			}
		}
		return out, nil
	}).Maybe()
	return m
}

func newKeyApp(t *testing.T, f *keyData) *fiber.App {
	t.Helper()
	finder := f.finder(t)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sh, _ := session.NewWithStore()
	app.Use(sh)
	app.Use(func(c fiber.Ctx) error { // the sign-in of a test
		if u := c.Get("X-Test-User"); u != "" {
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
			session.FromContext(c).Set(authmw.SessionKeyTenantID, u)
		}
		return c.Next()
	})
	app.Use(authmw.TenantInjection(finder, zap.NewNop()))
	view.New(nil, nil, zap.NewNop()).WithKeyFinder(finder).RegisterKeyRoute(app)
	app.Get("/probe", func(c fiber.Ctx) error { return c.SendString(tenant.Get(c.Context())) })
	return app
}

func send(t *testing.T, app *fiber.App, method, path, form, cookie, user string) (code int, body, loc, ck string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	ck = cookie
	for _, c := range resp.Cookies() {
		ck = c.Name + "=" + c.Value
	}
	return resp.StatusCode, string(b), resp.Header.Get("Location"), ck
}

const id1, id2 = "6b2453dd9800000000000d01", "6b2453dd9800000000000d02"

func keysFixture() *keyData {
	return &keyData{
		members: map[string]map[string]bool{"shared1": {"alice": true}, "shared2": {"alice": true}, "theirs": {"bob": true}},
		names:   map[string]string{"alice": "Personal", "shared1": "Team", "shared2": "Club"},
		tasks:   map[string]map[string]string{},
	}
}

// S1: HERO-12 exists only in my shared tenant and I am in my personal one: the
// GET asks first and changes nothing (a GET must never switch the session); the
// POST on the confirm button switches the session and opens the task.
func TestKeyLink_OneMatchInAnotherTenantAsksThenSwitches(t *testing.T) {
	f := keysFixture()
	f.tasks["shared1"] = map[string]string{"HERO-12": id1}
	app := newKeyApp(t, f)
	_, body, _, ck := send(t, app, "GET", "/probe", "", "", "alice")
	require.Equal(t, "alice", body)

	code, page, loc, ck := send(t, app, "GET", "/t/HERO-12", "", ck, "")
	assert.Equal(t, http.StatusOK, code, "a confirm page, not a redirect")
	assert.Empty(t, loc)
	assert.Contains(t, page, "This task is in")
	assert.Contains(t, page, "Team")
	assert.Contains(t, page, "Switch and open")
	assert.NotContains(t, page, "/tasks/"+id1, "no way to the task before the confirm")
	for i := 0; i < 3; i++ { // a prefetch, a refresh, an embedded image: still the same tenant
		code, _, _, ck = send(t, app, "GET", "/t/HERO-12", "", ck, "")
		require.Equal(t, http.StatusOK, code)
	}
	_, body, _, _ = send(t, app, "GET", "/probe", "", ck, "")
	assert.Equal(t, "alice", body, "following the link did not change the session tenant")

	code, _, loc, ck = send(t, app, "POST", "/t/HERO-12/open", "tenant=shared1", ck, "")
	assert.Equal(t, http.StatusSeeOther, code)
	assert.Equal(t, "/tasks/"+id1, loc)
	_, body, _, _ = send(t, app, "GET", "/probe", "", ck, "")
	assert.Equal(t, "shared1", body, "the confirm switched the session")
}

// A key found only in the current tenant just opens, no switch.
func TestKeyLink_CurrentTenantOnlyOpens(t *testing.T) {
	f := keysFixture()
	f.tasks["alice"] = map[string]string{"HERO-1": id1}
	app := newKeyApp(t, f)
	_, _, _, ck := send(t, app, "GET", "/probe", "", "", "alice")
	code, _, loc, ck := send(t, app, "GET", "/t/HERO-1", "", ck, "")
	assert.Equal(t, http.StatusSeeOther, code)
	assert.Equal(t, "/tasks/"+id1, loc)
	_, body, _, _ := send(t, app, "GET", "/probe", "", ck, "")
	assert.Equal(t, "alice", body)
}

// S2: the key exists in two of my tenants: a chooser, nothing switched; the
// pick opens that tenant's task.
func TestKeyLink_TwoMatchesShowAChooser(t *testing.T) {
	f := keysFixture()
	f.tasks["alice"] = map[string]string{"HERO-12": id1}
	f.tasks["shared1"] = map[string]string{"HERO-12": id2}
	app := newKeyApp(t, f)
	_, _, _, ck := send(t, app, "GET", "/probe", "", "", "alice")

	code, body, _, ck := send(t, app, "GET", "/t/HERO-12", "", ck, "")
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, "HERO-12 is in more than one tenant")
	assert.Contains(t, body, `value="shared1"`)
	assert.Contains(t, body, `action="/t/HERO-12/open"`)
	_, probe, _, _ := send(t, app, "GET", "/probe", "", ck, "")
	assert.Equal(t, "alice", probe, "showing the chooser switches nothing")

	code, _, loc, ck := send(t, app, "POST", "/t/HERO-12/open", url.Values{"tenant": {"shared1"}}.Encode(), ck, "")
	assert.Equal(t, http.StatusSeeOther, code)
	assert.Equal(t, "/tasks/"+id2, loc)
	_, probe, _, _ = send(t, app, "GET", "/probe", "", ck, "")
	assert.Equal(t, "shared1", probe)
}

// S3: a key that exists only in a tenant I do not belong to is 404, with the
// same body as a key that exists nowhere; the chooser cannot be used to reach
// it either, and nothing is switched.
func TestKeyLink_ForeignTenantIsPlain404(t *testing.T) {
	f := keysFixture()
	f.tasks["theirs"] = map[string]string{"HERO-12": id1}
	app := newKeyApp(t, f)
	_, _, _, ck := send(t, app, "GET", "/probe", "", "", "alice")

	c1, b1, _, _ := send(t, app, "GET", "/t/HERO-12", "", ck, "")
	c2, b2, _, _ := send(t, app, "GET", "/t/HERO-99", "", ck, "")
	assert.Equal(t, http.StatusNotFound, c1)
	assert.Equal(t, c2, c1)
	assert.Equal(t, b2, b1, "indistinguishable from an unknown key")

	for _, pick := range []string{"theirs", "nowhere", ""} {
		code, body, _, ck2 := send(t, app, "POST", "/t/HERO-12/open", url.Values{"tenant": {pick}}.Encode(), ck, "")
		assert.Equal(t, http.StatusNotFound, code, pick)
		assert.Equal(t, b2, body, pick)
		_, probe, _, _ := send(t, app, "GET", "/probe", "", ck2, "")
		assert.Equal(t, "alice", probe, "nothing switched")
	}
}

// A malformed key is the same plain 404.
func TestKeyLink_MalformedKey(t *testing.T) {
	app := newKeyApp(t, keysFixture())
	_, _, _, ck := send(t, app, "GET", "/probe", "", "", "alice")
	code, _, _, _ := send(t, app, "GET", "/t/not-a-key!", "", ck, "")
	assert.Equal(t, http.StatusNotFound, code)
}

// The chooser shows tenant and task titles as plain text.
func TestKeyChoice_EscapesText(t *testing.T) {
	f := keysFixture()
	f.names["shared1"] = `<img src=x onerror=alert(1)>`
	f.tasks["alice"] = map[string]string{"HERO-12": id1}
	f.tasks["shared1"] = map[string]string{"HERO-12": id2}
	app := newKeyApp(t, f)
	_, _, _, ck := send(t, app, "GET", "/probe", "", "", "alice")
	_, body, _, _ := send(t, app, "GET", "/t/HERO-12", "", ck, "")
	assert.NotContains(t, body, "<img src=x")
}

// The confirm page shows the tenant and title as plain text.
func TestKeyConfirm_EscapesText(t *testing.T) {
	f := keysFixture()
	f.names["shared1"] = `<img src=x onerror=alert(1)>`
	f.tasks["shared1"] = map[string]string{"HERO-12": id2}
	app := newKeyApp(t, f)
	_, _, _, ck := send(t, app, "GET", "/probe", "", "", "alice")
	_, body, _, _ := send(t, app, "GET", "/t/HERO-12", "", ck, "")
	assert.Contains(t, body, "&lt;img src=x")
	assert.NotContains(t, body, "<img src=x")
}
