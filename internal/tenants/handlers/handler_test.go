package handlers_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/handlers"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// fakeSvc is a tenant registry in memory: member[tenant] is the users in it.
type fakeSvc struct {
	member  map[string]map[string]bool
	choices map[string][]tenants.Choice
	err     error
}

func (f *fakeSvc) OwnerOf(_ context.Context, id string) (string, error) { return id, nil }

func (f *fakeSvc) OwnedBy(_ context.Context, id string) ([]string, error) { return []string{id}, nil }

func (f *fakeSvc) EnsurePersonal(context.Context, string) error { return nil }

func (f *fakeSvc) Choices(_ context.Context, userID string) ([]tenants.Choice, error) {
	return f.choices[userID], f.err
}

func (f *fakeSvc) IsMember(_ context.Context, tenantID, userID string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	return tenantID == userID || f.member[tenantID][userID], nil
}

// env wires the real order: session, tenant injection, then the routes; /probe
// reports the tenant and the actor a request would work under.
type env struct {
	app *fiber.App
	svc *fakeSvc
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{svc: &fakeSvc{member: map[string]map[string]bool{}, choices: map[string][]tenants.Choice{}}}
	e.app = fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sh, _ := session.NewWithStore()
	e.app.Use(sh)
	e.app.Use(func(c fiber.Ctx) error { // the sign-in of a test: X-Test-User is the user id
		if u := c.Get("X-Test-User"); u != "" {
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
			session.FromContext(c).Set(authmw.SessionKeyTenantID, u)
		}
		return c.Next()
	})
	e.app.Use(authmw.TenantInjection(e.svc, zap.NewNop()))
	handlers.New(e.svc, zap.NewNop()).RegisterRoutes(e.app)
	e.app.Get("/probe", func(c fiber.Ctx) error {
		return c.SendString("tenant=" + tenant.Get(c.Context()) + " actor=" + actor.FromContext(c.Context(), "").ID)
	})
	return e
}

// do sends a request and returns status, body and the session cookie to carry on.
func (e *env) do(t *testing.T, method, path, form, cookie string, hdr map[string]string) (status int, body, newCookie string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := e.app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	for _, c := range resp.Cookies() {
		cookie = c.Name + "=" + c.Value
	}
	return resp.StatusCode, string(b), cookie
}

func shared(users ...string) map[string]bool {
	m := map[string]bool{}
	for _, u := range users {
		m[u] = true
	}
	return m
}

// S1: after switching to a shared tenant the request works under it (every
// storage filter reads that tenant), the actor stays the person, and a later
// switch back returns to the personal tenant.
func TestSwitch_ChangesTheTenantNotTheActor(t *testing.T) {
	e := newEnv(t)
	e.svc.member["shared1"] = shared("alice")

	_, body, ck := e.do(t, "GET", "/probe", "", "", map[string]string{"X-Test-User": "alice"})
	assert.Equal(t, "tenant=alice actor=alice", body, "personal until a switch")

	code, _, ck := e.do(t, "POST", "/tenants/switch", url.Values{"tenant": {"shared1"}}.Encode(), ck, nil)
	assert.Equal(t, http.StatusSeeOther, code, "the form post is redirected")
	_, body, ck = e.do(t, "GET", "/probe", "", ck, nil)
	assert.Equal(t, "tenant=shared1 actor=alice", body)

	code, _, ck = e.do(t, "POST", "/tenants/switch", url.Values{"tenant": {"alice"}}.Encode(), ck, nil)
	assert.Equal(t, http.StatusSeeOther, code)
	_, body, _ = e.do(t, "GET", "/probe", "", ck, nil)
	assert.Equal(t, "tenant=alice actor=alice", body)
}

// S2: a tenant the user is not a member of is refused and the current tenant
// does not change; a tenant that does not exist, or a malformed id, is refused
// the same way.
func TestSwitch_ForeignTenantRefused_NothingChanges(t *testing.T) {
	e := newEnv(t)
	e.svc.member["theirs"] = shared("bob")
	_, _, ck := e.do(t, "GET", "/probe", "", "", map[string]string{"X-Test-User": "alice"})

	for _, want := range []string{"theirs", "nowhere", "", "../x"} {
		code, _, c2 := e.do(t, "POST", "/tenants/switch", url.Values{"tenant": {want}}.Encode(), ck, nil)
		assert.Equal(t, http.StatusForbidden, code, want)
		_, body, _ := e.do(t, "GET", "/probe", "", c2, nil)
		assert.Equal(t, "tenant=alice actor=alice", body, "still personal after asking for %q", want)
	}
}

// A user removed from the tenant they were working in lands back in their
// personal tenant on the next request, and the stale choice is forgotten.
func TestRemovedFromTenant_FallsBackToPersonal(t *testing.T) {
	e := newEnv(t)
	e.svc.member["shared1"] = shared("alice")
	_, _, ck := e.do(t, "GET", "/probe", "", "", map[string]string{"X-Test-User": "alice"})
	_, _, ck = e.do(t, "POST", "/tenants/switch", url.Values{"tenant": {"shared1"}}.Encode(), ck, nil)
	_, body, ck := e.do(t, "GET", "/probe", "", ck, nil)
	require.Equal(t, "tenant=shared1 actor=alice", body)

	delete(e.svc.member["shared1"], "alice")
	_, body, ck = e.do(t, "GET", "/probe", "", ck, nil)
	assert.Equal(t, "tenant=alice actor=alice", body)

	e.svc.member["shared1"]["alice"] = true // added back: the old choice is not resurrected
	_, body, _ = e.do(t, "GET", "/probe", "", ck, nil)
	assert.Equal(t, "tenant=alice actor=alice", body)
}

// A registry that cannot answer fails the request; it must not fall back to
// the personal tenant under a shared tenant's choice.
func TestRegistryDown_FailsClosed(t *testing.T) {
	e := newEnv(t)
	e.svc.member["shared1"] = shared("alice")
	_, _, ck := e.do(t, "GET", "/probe", "", "", map[string]string{"X-Test-User": "alice"})
	_, _, ck = e.do(t, "POST", "/tenants/switch", url.Values{"tenant": {"shared1"}}.Encode(), ck, nil)
	e.svc.err = errors.New("mongo down")
	code, _, _ := e.do(t, "GET", "/probe", "", ck, nil)
	assert.Equal(t, http.StatusInternalServerError, code)
}

// Signed-out requests get 401 on both routes.
func TestSwitcherRoutes_NeedASession(t *testing.T) {
	e := newEnv(t)
	for _, r := range [][2]string{{"GET", "/tenants/switcher"}, {"POST", "/tenants/switch"}} {
		code, _, _ := e.do(t, r[0], r[1], "tenant=x", "", nil)
		assert.Equal(t, http.StatusUnauthorized, code, r[1])
	}
}

// One tenant: nothing is drawn. Several: a chip per tenant, the current one
// not a button, a help sheet, and a tenant name is plain text.
func TestSwitcher_DrawnOnlyForSeveralTenants_Escaped(t *testing.T) {
	e := newEnv(t)
	e.svc.choices["alice"] = []tenants.Choice{{ID: "alice", Name: "Personal", Personal: true, Role: model.RoleOwner}}
	e.svc.choices["bob"] = []tenants.Choice{
		{ID: "bob", Name: "Personal", Personal: true, Role: model.RoleOwner},
		{ID: "s1", Name: `<img src=x onerror=alert(1)>`, Role: model.RoleMember},
	}
	code, body, _ := e.do(t, "GET", "/tenants/switcher", "", "", map[string]string{"X-Test-User": "alice"})
	assert.Equal(t, http.StatusOK, code)
	assert.Empty(t, body)

	code, body, _ = e.do(t, "GET", "/tenants/switcher", "", "", map[string]string{"X-Test-User": "bob"})
	assert.Equal(t, http.StatusOK, code)
	assert.Contains(t, body, `value="s1"`, "the other tenant is a button")
	assert.NotContains(t, body, `value="bob"`, "the current tenant is not")
	assert.Contains(t, body, "help-tenants")
	assert.NotContains(t, body, "<img src=x")
	assert.Contains(t, body, "&lt;img src=x")
}
