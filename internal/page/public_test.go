package page

import (
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
)

func TestHost_PublicPageGetsTheStripAndNoTaskData(t *testing.T) {
	const pubSlug, taskSlug = "PubPubPubPubPubPubPu12", "TaskTaskTaskTaskTask12"
	app := fiber.New()
	pub := &Page{ID: bson.NewObjectID(), Slug: pubSlug, Kind: KindPublic, Title: "Shared", SHA256: "aa"}
	task := &Page{ID: bson.NewObjectID(), Slug: taskSlug, Kind: KindQuestions, Title: "Task", TaskKey: "HERO-12", SHA256: "bb"}
	Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin},
		serving(t, pub, task), zap.NewNop())
	app.Use(func(c fiber.Ctx) error { return c.SendStatus(hubMarker) })

	// The page itself, as the frame loads it (and for a client that sends no destination).
	for _, dest := range []string{"iframe", ""} {
		resp, body := get(t, app, "iamhero.page", "/p/"+pubSlug, map[string]string{"Sec-Fetch-Dest": dest})
		assert.Equal(t, http.StatusOK, resp.StatusCode, dest)
		assertLocked(t, resp)
		assert.Equal(t, Policy(testHubOrigin, testPagesOrigin), resp.Header.Get("Content-Security-Policy"))
		assert.Equal(t, payloadHTML, body, "the stored bytes, never rewritten (%s)", dest)
		assert.Equal(t, "Sec-Fetch-Dest", resp.Header.Get("Vary"))
	}

	// Opened in a tab: our wrapper, the strip, and the page in a frame that cannot navigate the tab.
	resp, body := get(t, app, "iamhero.page", "/p/"+pubSlug, map[string]string{"Sec-Fetch-Dest": "document"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assertLocked(t, resp)
	assert.Equal(t, wrapperCSP, resp.Header.Get("Content-Security-Policy"), "the wrapper has no script and may only frame itself")
	assert.Contains(t, body, "Made with")
	assert.Contains(t, body, "we have not reviewed it")
	assert.Contains(t, body, "Never enter passwords here.")
	assert.Contains(t, body, `src="/p/`+pubSlug+`?frame=1&amp;sha=aa"`, "the frame loads the public page")
	assert.Contains(t, body, `sandbox="allow-scripts allow-popups"`)
	assert.NotContains(t, body, "allow-top-navigation", "the page cannot replace the tab")
	assert.NotContains(t, body, "allow-same-origin")
	assert.NotContains(t, body, "<script", "the strip cannot be changed by script")
	assert.NotContains(t, body, "<title>Task", "no task data")
	for _, leak := range []string{"HERO-12", "read-only", "Read-only", "AI agent", "task"} {
		assert.NotContains(t, body, leak, "nothing about the task, the author or the account")
	}

	resp, _ = get(t, app, "iamhero.page", "/q/"+pubSlug, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a public page is not served as a task page")
	assertLocked(t, resp)
	resp, _ = get(t, app, "iamhero.page", "/p/"+taskSlug, nil)
	assert.Equal(t, http.StatusNotFound, resp.StatusCode, "a task page is not served as a public page")
	assertLocked(t, resp)
	resp, body = get(t, app, "iamhero.page", "/q/"+taskSlug, map[string]string{"Sec-Fetch-Dest": "document"})
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, body, "<iframe", "a task page opened as a document still gets the wrapper")
	assert.NotContains(t, body, "Never enter passwords", "the task page keeps its own strip")
}
