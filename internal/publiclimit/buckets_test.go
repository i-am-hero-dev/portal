package publiclimit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/entitlements"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/tenant"
)

// budget is the runner budget of a hub without a config value.
var budget = RunnerBudget{API: 3600, Beat: 1200}

// get sends a GET from user (or anonymous when "") with one bearer value.
func get(t *testing.T, app *fiber.App, path, user, bearerTok string) *resp {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	if bearerTok != "" {
		req.Header.Set("Authorization", "Bearer "+bearerTok)
	}
	r, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	defer func() { require.NoError(t, r.Body.Close()) }()
	return &resp{StatusCode: r.StatusCode, Header: r.Header}
}

// resp is the part of a response the tests read; the body is already closed.
type resp struct {
	StatusCode int
	Header     http.Header
}

func testRules() []Rule {
	return []Rule{{Name: "thing", Limit: 3, Window: time.Minute, UserLimit: 5, Match: prefix("/thing")}}
}

// People behind one IP must not block each other: each signed-in user has
// their own bucket, and a signed-in user is not counted against the IP's.
func TestLate_TwoUsersOneIPDoNotShareBucket(t *testing.T) {
	app := newApp(testRules())
	for range 5 {
		assert.Equal(t, 200, get(t, app, "/thing", "alice", "").StatusCode)
	}
	assert.Equal(t, 429, get(t, app, "/thing", "alice", "").StatusCode, "alice used her 5")
	// Bob, same IP, is untouched; so is the anonymous bucket.
	for range 5 {
		assert.Equal(t, 200, get(t, app, "/thing", "bob", "").StatusCode)
	}
	for range 3 {
		assert.Equal(t, 200, get(t, app, "/thing", "", "").StatusCode)
	}
}

func TestLate_AnonymousStillLimitedPerIP(t *testing.T) {
	app := newApp(testRules())
	for range 3 {
		require.Equal(t, 200, get(t, app, "/thing", "", "").StatusCode)
	}
	assert.Equal(t, 429, get(t, app, "/thing", "", "").StatusCode)
}

// The refusal carries Retry-After and the X-Error text the htmx layer shows.
func TestRefusal_HasRetryAfterAndMessage(t *testing.T) {
	app := newApp(testRules())
	for range 3 {
		get(t, app, "/thing", "", "")
	}
	r := get(t, app, "/thing", "", "")
	require.Equal(t, 429, r.StatusCode)
	assert.NotEmpty(t, r.Header.Get("Retry-After"))
	assert.Contains(t, r.Header.Get("X-Error"), "Too+many+requests")
}

// Webhooks are counted per hook, not per IP: a busy hook does not stop
// another one coming from the same address.
func TestEarly_HooksPerHookNotPerIP(t *testing.T) {
	app := newApp(DefaultRules(budget))
	for range 120 {
		require.Equal(t, 200, get(t, app, "/hooks/in/ihk_a", "", "").StatusCode)
	}
	assert.Equal(t, 429, get(t, app, "/hooks/in/ihk_a", "", "").StatusCode)
	assert.Equal(t, 200, get(t, app, "/hooks/in/ihk_b", "", "").StatusCode)
}

// One runner token has its own budget even behind a shared address.
func TestEarly_RunnerPerToken(t *testing.T) {
	app := newApp(DefaultRules(budget))
	for range budget.API {
		require.Equal(t, 200, get(t, app, "/api/runner/v1/poll", "", "tok-a").StatusCode)
	}
	assert.Equal(t, 429, get(t, app, "/api/runner/v1/poll", "", "tok-a").StatusCode)
	assert.Equal(t, 200, get(t, app, "/api/runner/v1/poll", "", "tok-b").StatusCode)
}

type fakeNotifier struct{ got [][2]string }

func (f *fakeNotifier) Refused(_ context.Context, limiter, kind string) {
	f.got = append(f.got, [2]string{limiter, kind})
}

func TestRefusal_NotifiesWithNameAndKindOnly(t *testing.T) {
	n := &fakeNotifier{}
	app := newApp(testRules(), WithNotifier(n))
	for range 3 {
		get(t, app, "/thing", "", "")
	}
	get(t, app, "/thing", "", "")
	for range 5 {
		get(t, app, "/thing", "carol", "")
	}
	get(t, app, "/thing", "carol", "")
	assert.Equal(t, [][2]string{{"thing", "ip"}, {"thing", "user"}}, n.got)
}

// --- MailNotifier: at most one mail per limiter per hour ---

type memOnce struct{ seen map[string]bool }

func (m *memOnce) Once(_ context.Context, key string, _ time.Duration) (bool, error) {
	if m.seen[key] {
		return false, nil
	}
	m.seen[key] = true
	return true, nil
}

func TestMailNotifier_ThrottledPerLimiter(t *testing.T) {
	var subjects, bodies []string
	n := NewMailNotifier(&memOnce{seen: map[string]bool{}}, func(_ context.Context, _, subject, body string) error {
		subjects, bodies = append(subjects, subject), append(bodies, body)
		return nil
	}, []string{"owner@example.com"}, zap.NewNop())
	n.spawn = func(f func()) { f() }

	for range 50 {
		n.Refused(context.Background(), "oauthreg", "ip")
	}
	n.Refused(context.Background(), "magiclink", "email")
	require.Len(t, subjects, 2, "one mail per limiter, not per refusal")
	assert.Contains(t, subjects[0], "oauthreg")
	assert.Contains(t, bodies[0], "key kind: ip")
	assert.NotContains(t, bodies[0], "192.")
}

// A person's budget is one for all tenants they work in, and two members of a
// shared tenant do not use up each other's.
func TestLate_BudgetIsThePersonsInEveryTenant(t *testing.T) {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		ctx := tenant.Set(c.Context(), c.Query("tenant"))
		c.SetContext(actor.WithPerson(ctx, c.Query("person")))
		return c.Next()
	})
	app.Use(NewLate(entitlements.NewMemoryRateLimiter(nil), zap.NewNop(), testRules()))
	app.All("/*", func(c fiber.Ctx) error { return c.SendStatus(http.StatusOK) })
	for range 5 {
		require.Equal(t, 200, get(t, app, "/thing?tenant=alice&person=alice", "", "").StatusCode)
	}
	assert.Equal(t, 429, get(t, app, "/thing?tenant=shared&person=alice", "", "").StatusCode, "another tenant gives no new budget")
	assert.Equal(t, 200, get(t, app, "/thing?tenant=shared&person=bob", "", "").StatusCode, "another member has their own")
}
