package apps

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/ory/dockertest/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/pkg/demomode"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/dockertool/dockerredis"
	"iamhero.dev/pkg/mg"
)

// mutatingRoutes boots the real hub against throw-away Mongo and Redis
// containers and returns every POST/PUT/PATCH/DELETE route it registered,
// as "METHOD pattern". It skips (not fails) when Docker is not available or
// under -short, like the other container tests.
func mutatingRoutes(t *testing.T) []string {
	t.Helper()
	if testing.Short() {
		t.Skip("boots the hub on containers")
	}
	if pool, err := dockertest.NewPool(""); err != nil || pool.Client.Ping() != nil {
		t.Skip("docker is not available")
	}
	m, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Stop() })
	r, err := dockerredis.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Stop() })

	t.Setenv("MONGO_URI", m.URI)
	t.Setenv("REDIS_URI", r.URI)
	t.Setenv("APP_ENV", "test")
	t.Setenv("ENCRYPTION_KEY", "0123456789abcdef0123456789abcdef") // webhooks are wired only with a key
	// make test exports the developer's .env; an Apple key path there that
	// points to a file not on this machine would fail NewHub. The test needs
	// no OAuth provider, so Apple sign-in is switched off here.
	t.Setenv("APPLE_PRIVATE_KEY_PATH", "")
	cfg, err := config.Load()
	require.NoError(t, err)
	ses := mg.NewSessionBuilder(m.URI, "demo_routes")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })

	app, err := NewHub(zap.NewNop(), cfg, ses)
	require.NoError(t, err)

	seen := map[string]bool{}
	routes := app.GetRoutes(true)
	for i := range routes {
		rt := &routes[i]
		switch rt.Method {
		case "POST", "PUT", "PATCH", "DELETE":
			seen[rt.Method+" "+rt.Path] = true
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// concretePath turns a router pattern into a request path: ":name" and "*"
// become a plain segment, which is all demomode.Restricted needs.
func concretePath(pattern string) string {
	segs := strings.Split(pattern, "/")
	for i, s := range segs {
		if strings.HasPrefix(s, ":") || s == "*" {
			segs[i] = "x"
		}
	}
	return strings.Join(segs, "/")
}

// Every mutating route the hub registers is classified for the shared demo:
// blocked by demomode.Restricted, or listed in the allow tables. A new route
// that is neither fails here, so nobody ships a route that a demo visitor
// can use without anybody having decided that (HERO-264: /approve was not
// blocked and let a demo session sign in a device as the demo user).
func TestDemo_EveryMutatingRouteIsClassified(t *testing.T) {
	routes := mutatingRoutes(t)
	require.NotEmpty(t, routes)

	var unclassified []string
	registered := map[string]bool{}
	for _, route := range routes {
		registered[route] = true
		method, pattern, _ := strings.Cut(route, " ")
		blocked := demomode.Restricted(method, concretePath(pattern))
		allowed := demoAllowedOwnData[route] || demoAllowedNotSession[route] || demoAllowedWhenPlanning[route]
		switch {
		case blocked && allowed:
			t.Errorf("%s is blocked for the demo AND in an allow table: remove it from the table", route)
		case !blocked && !allowed:
			unclassified = append(unclassified, route)
		}
	}
	assert.Empty(t, unclassified, "mutating routes not classified for the demo: block them in pkg/demomode/restrict.go "+
		"or list them in hub_demo_routes_allow_test.go")

	// A table entry for a route that no longer exists is a stale decision.
	for _, table := range []map[string]bool{demoAllowedOwnData, demoAllowedNotSession} {
		for route := range table {
			assert.True(t, registered[route], "allow table lists %s, which the hub does not register", route)
		}
	}
}

// The routes that hand out another session or sign someone in must be
// blocked for a demo session (HERO-264).
func TestDemo_ApproveRoutesAreBlocked(t *testing.T) {
	for _, p := range []string{"/approve", "/approve/code", "/Approve/", "//approve"} {
		assert.True(t, demomode.Restricted("POST", p), p)
	}
	assert.True(t, demomode.Restricted("GET", "/approve"), "the approval page too")
}
