//go:build integration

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
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	authmw "iamhero.dev/internal/auth/middleware"
	"iamhero.dev/internal/tenants/handlers"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// S1 end to end on a real database: a user in a personal and a shared tenant
// lists tasks the way the storages do (mg.MustWithTenant on the context the
// middleware set); before the switch only the personal tasks come back, after
// it only the shared tenant's. A stranger who tries to switch into the shared
// tenant is refused and keeps seeing their own.
func TestSwitch_ListsOnlyTheCurrentTenantsTasks(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_tenant_switch")
	ctx := context.Background()
	require.NoError(t, ses.Connect(ctx))
	t.Cleanup(func() { _ = ses.Client().Disconnect(ctx) })

	alice, mallory, shared := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	store := tenantstorage.New(ses)
	require.NoError(t, store.EnsureIndexes(ctx))
	now := utc.Now()
	require.NoError(t, store.EnsurePersonal(ctx, alice, now))
	require.NoError(t, store.EnsurePersonal(ctx, mallory, now))
	_, err = ses.Collection("tenants").InsertOne(ctx, bson.D{{Key: "_id", Value: shared}, {Key: "name", Value: "Family"}, {Key: "ownerID", Value: alice}, {Key: "personal", Value: false}})
	require.NoError(t, err)
	_, err = ses.Collection("tenant_members").InsertOne(ctx, bson.D{{Key: "tenantID", Value: shared}, {Key: "userID", Value: alice}, {Key: "role", Value: "member"}, {Key: "joinedAt", Value: now}})
	require.NoError(t, err)
	for _, tid := range []string{alice.Hex(), alice.Hex(), shared.Hex(), mallory.Hex()} {
		_, err = ses.Collection("tasks").InsertOne(ctx, bson.D{{Key: "tenantID", Value: tid}, {Key: "title", Value: "t of " + tid}})
		require.NoError(t, err)
	}

	svc, err := tenantservice.New(store)
	require.NoError(t, err)
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error {
		return c.Status(errx.HTTPStatus(err)).SendString(err.Error())
	}})
	sh, _ := session.NewWithStore()
	app.Use(sh)
	app.Use(func(c fiber.Ctx) error {
		if u := c.Get("X-Test-User"); u != "" {
			session.FromContext(c).Set(authmw.SessionKeyUserID, u)
			session.FromContext(c).Set(authmw.SessionKeyTenantID, u)
		}
		return c.Next()
	})
	app.Use(authmw.TenantInjection(svc, zap.NewNop()))
	handlers.New(svc, zap.NewNop()).RegisterRoutes(app)
	app.Get("/tasks", func(c fiber.Ctx) error {
		n, err := ses.Collection("tasks").CountDocuments(c.Context(), mg.MustWithTenant(c.Context(), bson.D{}))
		if err != nil {
			return err
		}
		return c.SendString(strings.Repeat("x", int(n)))
	})

	send := func(method, path, form, cookie string, hdr map[string]string) (int, string, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		resp, err := app.Test(req)
		require.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		for _, ck := range resp.Cookies() {
			cookie = ck.Name + "=" + ck.Value
		}
		return resp.StatusCode, string(b), cookie
	}

	_, body, ck := send("GET", "/tasks", "", "", map[string]string{"X-Test-User": alice.Hex()})
	require.Equal(t, "xx", body, "personal: her two tasks")
	code, _, ck := send("POST", "/tenants/switch", url.Values{"tenant": {shared.Hex()}}.Encode(), ck, nil)
	require.Equal(t, http.StatusSeeOther, code)
	_, body, _ = send("GET", "/tasks", "", ck, nil)
	require.Equal(t, "x", body, "shared: only the shared tenant's task")

	// The stranger cannot get in and still sees only her own task.
	_, _, mck := send("GET", "/tasks", "", "", map[string]string{"X-Test-User": mallory.Hex()})
	code, _, mck = send("POST", "/tenants/switch", url.Values{"tenant": {shared.Hex()}}.Encode(), mck, nil)
	require.Equal(t, http.StatusForbidden, code)
	_, body, _ = send("GET", "/tasks", "", mck, nil)
	require.Equal(t, "x", body)
}
