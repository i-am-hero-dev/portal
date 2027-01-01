package handlers_test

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
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/tenants"
	"iamhero.dev/internal/tenants/handlers"
	handlermocks "iamhero.dev/internal/tenants/handlers/mocks"
	"iamhero.dev/internal/tenants/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/errx"
)

var token = strings.Repeat("ab", 32)

// linkApp serves the invite link and the tenants page to the user that the
// header X-Test-User names; no header is a signed-out visitor.
func linkApp(t *testing.T) (*fiber.App, *handlermocks.Registry) {
	t.Helper()
	svc := handlermocks.NewRegistry(t)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sh, _ := session.NewWithStore()
	app.Use(sh)
	app.Use(func(c fiber.Ctx) error {
		if u := c.Get("X-Test-User"); u != "" {
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
			session.FromContext(c).Set(authmw.SessionKeyEmail, u+"@example.com")
		}
		err := c.Next()
		if now, ok := session.FromContext(c).Get(authmw.SessionKeyTenantID).(string); ok {
			c.Set("X-Test-Tenant", now)
		}
		return err
	})
	people := handlers.NewPeople(svc, func(context.Context, []string) (map[string]string, error) { return nil, nil }, "https://hub.example", zap.NewNop())
	people.RegisterPublicRoutes(app)
	people.RegisterRoutes(app)
	return app, svc
}

func call(t *testing.T, app *fiber.App, method, path, user string, form url.Values) (*http.Response, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Test-User", user)
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	t.Cleanup(func() { _ = resp.Body.Close() })
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(body)
}

var open = &tenants.InviteView{State: tenants.InviteOpen, TenantID: "team", TenantName: "Acme team", InviterID: "alice"}

// A signed-out visitor reads what they are invited to and is brought back after
// the sign-in; the address holds a credential.
func TestInviteLink_SignedOut(t *testing.T) {
	app, svc := linkApp(t)
	svc.EXPECT().LookInvite(mock.Anything, token, "").Return(open, nil)
	resp, body := call(t, app, http.MethodGet, "/invite?t="+token, "", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, body, "Acme team")
	assert.Contains(t, body, "Sign in to join")
	assert.Contains(t, body, "You are invited to", "the inviter has no name: nobody is called member")
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Equal(t, "same-origin", resp.Header.Get("Referrer-Policy"))
	var back string
	for _, c := range resp.Cookies() {
		if c.Name == authmw.AfterLoginCookie {
			back, _ = url.QueryUnescape(c.Value)
		}
	}
	assert.Equal(t, "/invite?t="+token, back)

	resp, _ = call(t, app, http.MethodPost, "/invite", "", url.Values{"t": {token}})
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode, "signed out meanwhile: back to the link")
	assert.Equal(t, "/invite?t="+token, resp.Header.Get("Location"))
}

// Opening the link only looks; the form joins and opens the tenant.
func TestInviteLink_SignedIn(t *testing.T) {
	app, svc := linkApp(t)
	svc.EXPECT().LookInvite(mock.Anything, token, "bob").Return(open, nil).Once()
	_, body := call(t, app, http.MethodGet, "/invite?t="+token, "bob", nil)
	assert.Contains(t, body, "You join as bob@example.com")

	svc.EXPECT().Join(mock.Anything, token, "bob").Return(open, nil).Once()
	svc.EXPECT().IsMember(mock.Anything, "team", "bob").Return(true, nil)
	resp, body := call(t, app, http.MethodPost, "/invite", "bob", url.Values{"t": {token}})
	require.Equal(t, http.StatusSeeOther, resp.StatusCode, body)
	assert.Equal(t, "/today", resp.Header.Get("Location"))
	assert.Equal(t, "team", resp.Header.Get("X-Test-Tenant"), "the session works in the team now")

	svc.EXPECT().LookInvite(mock.Anything, token, "bob").Return(&tenants.InviteView{State: tenants.InviteMember, TenantName: "Acme team"}, nil)
	_, body = call(t, app, http.MethodGet, "/invite?t="+token, "bob", nil)
	assert.Contains(t, body, "You are already in")
}

// A dead link is gone and does not say whose it was; an unknown one is not found.
func TestInviteLink_Dead(t *testing.T) {
	for state, want := range map[tenants.InviteState]struct {
		code int
		says string
	}{
		tenants.InviteUsed:    {http.StatusGone, "was used"},
		tenants.InviteExpired: {http.StatusGone, "expired"},
		tenants.InviteUnknown: {http.StatusNotFound, "does not work"},
	} {
		app, svc := linkApp(t)
		view := &tenants.InviteView{State: state}
		svc.EXPECT().LookInvite(mock.Anything, token, "carol").Return(view, nil)
		svc.EXPECT().Join(mock.Anything, token, "carol").Return(view, nil)
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			path, form := "/invite?t="+token, url.Values(nil)
			if method == http.MethodPost {
				path, form = "/invite", url.Values{"t": {token}}
			}
			resp, body := call(t, app, method, path, "carol", form)
			assert.Equal(t, want.code, resp.StatusCode, "%s %s", method, state)
			assert.Contains(t, body, want.says)
			assert.NotContains(t, body, "Acme team")
		}
	}
}

// A member sees the tenant and no way to invite; what the service refuses is 403.
func TestTenantsPage_Member(t *testing.T) {
	app, svc := linkApp(t)
	svc.EXPECT().Shared(mock.Anything, "bob").Return([]tenants.SharedTenant{{ID: "team", Name: "Acme team", Role: model.RoleMember}}, nil)
	_, body := call(t, app, http.MethodGet, "/settings/tenants", "bob", nil)
	assert.Contains(t, body, "Acme team")
	assert.NotContains(t, body, "/invites")
	assert.NotContains(t, body, "OPEN INVITE")

	refused, id := errx.Forbidden("only the owner"), strings.Repeat("a", 24)
	svc.EXPECT().Invite(mock.Anything, "team", "bob").Return("", nil, refused)
	svc.EXPECT().CancelInvite(mock.Anything, "team", "bob", id).Return(refused)
	for method, path := range map[string]string{http.MethodPost: "/settings/tenants/team/invites", http.MethodDelete: "/settings/tenants/team/invites/" + id} {
		resp, _ := call(t, app, method, path, "bob", nil)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, method)
	}
}

// The link the owner gets carries the token on the public address.
func TestInvite_AnswersWithTheLink(t *testing.T) {
	app, svc := linkApp(t)
	svc.EXPECT().Invite(mock.Anything, "team", "alice").Return(token, &model.Invite{}, nil)
	resp, body := call(t, app, http.MethodPost, "/settings/tenants/team/invites", "alice", nil)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	assert.Contains(t, body, "https://hub.example/invite?t="+token)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
}

// The owner sees the open links of the tenant and can cancel one.
func TestTenantsPage_OwnerCancelsAnInvite(t *testing.T) {
	app, svc := linkApp(t)
	id := bson.NewObjectID()
	svc.EXPECT().Shared(mock.Anything, "alice").Return([]tenants.SharedTenant{{ID: "team", Name: "Acme team", Role: model.RoleOwner, Invites: []model.Invite{{ID: id, Hint: "abab"}}}}, nil)
	_, body := call(t, app, http.MethodGet, "/settings/tenants", "alice", nil)
	assert.Contains(t, body, `id="invite-row-`+id.Hex()+`"`)
	assert.Contains(t, body, "OPEN INVITE")
	assert.Contains(t, body, `hx-delete="/settings/tenants/team/invites/`+id.Hex()+`"`)

	svc.EXPECT().CancelInvite(mock.Anything, "team", "alice", id.Hex()).Return(nil).Once()
	resp, body := call(t, app, http.MethodDelete, "/settings/tenants/team/invites/"+id.Hex(), "alice", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode, body)
}
