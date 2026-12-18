package handlers_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// S3: a key is bound to the one tenant it was made in (the tenant the person
// was working in at creation). Whatever the same person later switches to, a
// request with that key works under its own tenant: the key made in the shared
// tenant reads the shared tenant, the one made in the personal tenant reads the
// personal one, and neither can be pointed at the other by a header.
func TestMiddleware_KeyIsBoundToItsCreationTenant(t *testing.T) {
	app, svc := newApp(t)
	mk := func(tenantID string) string {
		_, plain, err := svc.Create(tenant.Set(context.Background(), tenantID), &apitoken.CreateInput{Name: "k", Scopes: []string{"tasks:read"}})
		require.NoError(t, err)
		return plain
	}
	shared, personal := mk("shared1"), mk("alice")

	code, body := call(t, app, http.MethodGet, "/api/v1/tasks", shared)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "shared1|user", body)

	code, body = call(t, app, http.MethodGet, "/api/v1/tasks", personal)
	assert.Equal(t, http.StatusOK, code)
	assert.Equal(t, "alice|user", body)
}

// A request with a key acts for the key's maker, so what it creates and lists
// is the maker's; a key made before shared tenants acts for its tenant's person.
func TestMiddleware_RequestCarriesTheKeysMaker(t *testing.T) {
	app, svc := newApp(t)
	_, plain, err := svc.Create(actor.WithPerson(tenant.Set(context.Background(), "shared1"), "alice"), &apitoken.CreateInput{Name: "k", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	_, body := call(t, app, http.MethodGet, "/api/v1/owner", plain)
	assert.Equal(t, "alice", body)

	_, old, err := svc.Create(tenant.Set(context.Background(), "bob"), &apitoken.CreateInput{Name: "old", Scopes: []string{"tasks:read"}})
	require.NoError(t, err)
	_, body = call(t, app, http.MethodGet, "/api/v1/owner", old)
	assert.Equal(t, "bob", body, "no maker recorded: the tenant is the person")
}
