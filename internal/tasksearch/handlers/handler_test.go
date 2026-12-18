package handlers_test

import (
	"context"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasksearch"
	"iamhero.dev/internal/tasksearch/handlers"
)

type stubFinder struct{ out tasksearch.Outcome }

func (s stubFinder) Find(context.Context, string) (tasksearch.Outcome, error) { return s.out, nil }

func get(t *testing.T, out tasksearch.Outcome, target string) (status int, location, body string) {
	t.Helper()
	app := fiber.New()
	handlers.New(stubFinder{out: out}).RegisterRoutes(app)
	resp, err := app.Test(httptest.NewRequest("GET", target, nil))
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header.Get("Location"), string(b)
}

// Enter on a key goes straight to the task page.
func TestHandler_Page_JumpRedirectsToTask(t *testing.T) {
	code, loc, _ := get(t, tasksearch.Outcome{Jump: "abc123"}, "/search?q=HERO-520")
	assert.Equal(t, fiber.StatusSeeOther, code)
	assert.Equal(t, "/tasks/abc123", loc)
}

// The live list never redirects, even for a key: typing must not navigate.
func TestHandler_Results_NeverRedirects(t *testing.T) {
	code, loc, body := get(t, tasksearch.Outcome{Jump: "abc123", Hits: []tasksearch.Hit{{ID: "abc123", Key: "HERO-520", Title: "Global search", ProjectKey: "HERO", StatusLabel: "todo", StatusDot: "t-dot-todo", Open: true}}}, "/search/results?q=HERO-520")
	assert.Equal(t, fiber.StatusOK, code)
	assert.Empty(t, loc)
	assert.Contains(t, body, "HERO-520")
	assert.Contains(t, body, `href="/tasks/abc123"`)
}

// Titles and the query are agent- or user-written: markup must not survive.
func TestHandler_Results_EscapesPayloads(t *testing.T) {
	evil := `<img src=x onerror=alert(1)><script>alert(2)</script>[x](javascript:alert(3))`
	hit := tasksearch.Hit{ID: "abc", Key: "HERO-1", Title: evil, ProjectKey: "HERO", StatusLabel: "todo", StatusDot: "t-dot-todo", Open: true}
	_, _, body := get(t, tasksearch.Outcome{Hits: []tasksearch.Hit{hit}}, "/search/results?q=x")
	assert.NotContains(t, body, "<img")
	assert.NotContains(t, body, "<script>")
	assert.NotContains(t, body, "href=\"javascript:")

	_, _, body = get(t, tasksearch.Outcome{}, "/search/results?q="+"%3Cscript%3Ealert(1)%3C/script%3E")
	assert.NotContains(t, body, "<script>")
	assert.Contains(t, body, "No task matches")
}

func TestHandler_Results_EmptyQueryHint(t *testing.T) {
	_, _, body := get(t, tasksearch.Outcome{}, "/search/results")
	assert.Contains(t, body, "Type a task key")
}
