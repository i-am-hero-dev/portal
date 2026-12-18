package page

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
)

// uniqueTenant keeps a test's public pages apart from every other test's: the
// public cap counts per tenant.
func uniqueTenant() string { return "pub-" + bson.NewObjectID().Hex() }

func publishPublic(t *testing.T, s *Service, tid, title, html string) *Page {
	t.Helper()
	tok, _, err := s.NewPublicUploadLink(ctxFor(tid), title)
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "page.html", []byte(html))
	require.NoError(t, err)
	return p
}

func TestPublic_CreateCarriesNoTask(t *testing.T) {
	s := newSvc(t)
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Demo", "<h1>hi</h1>")
	assert.Equal(t, KindPublic, p.Kind)
	assert.True(t, p.TaskID.IsZero())
	assert.Empty(t, p.TaskKey)
	assert.Equal(t, "https://iamhero.page/p/"+p.Slug, PublicURL("https://iamhero.page", p))

	list, err := s.ListPublic(ctxFor(tid))
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, p.ID, list[0].ID)
	other, err := s.ListPublic(ctxFor(uniqueTenant()))
	require.NoError(t, err)
	assert.Empty(t, other, "another account sees none")
	_, err = s.List(ctxFor(tid), bson.ObjectID{})
	assert.ErrorIs(t, err, ErrNotFound, "a public page is never listed as a task's")
}

func TestPublic_CapPerAccount(t *testing.T) {
	s := newSvc(t)
	tid := uniqueTenant()
	docs := make([]any, 0, MaxPublic)
	for i := 0; i < MaxPublic; i++ {
		docs = append(docs, Page{ID: bson.NewObjectID(), TenantID: tid, Kind: KindPublic, Slug: newSlug()})
	}
	_, err := s.coll.InsertMany(context.Background(), docs)
	require.NoError(t, err)
	tok, _, err := s.NewPublicUploadLink(ctxFor(tid), "one too many")
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "p.html", []byte("<p>"))
	assert.ErrorIs(t, err, ErrTooManyP)
}

func TestPublic_UnpublishedAddressIsGone(t *testing.T) {
	s := newSvc(t)
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Demo", "<p>")
	_, err := s.Delete(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), p.Slug)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestPublic_GetPublicRefusesTaskPages(t *testing.T) {
	s := newSvc(t)
	tid := uniqueTenant()
	tp := publish(t, s, bson.NewObjectID())
	_, err := s.GetPublic(ctxFor("A"), tp.ID.Hex())
	assert.ErrorIs(t, err, ErrNotFound)
	pub := publishPublic(t, s, tid, "Demo", "<p>")
	_, err = s.GetPublic(ctxFor(uniqueTenant()), pub.ID.Hex())
	assert.ErrorIs(t, err, ErrNotFound, "another account cannot load it")
}

func TestPublic_PublishCopy(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	src, err := s.create(ctxFor("A"), task, "HERO-9", "Frames", []byte("<b>frames</b>"))
	require.NoError(t, err)
	cp, err := s.PublishCopy(ctxFor("A"), src)
	require.NoError(t, err)
	assert.Equal(t, KindPublic, cp.Kind)
	assert.NotEqual(t, src.Slug, cp.Slug, "a new address")
	assert.True(t, cp.TaskID.IsZero())
	assert.Empty(t, cp.TaskKey)
	assert.Equal(t, "Frames", cp.Title)
	got, err := s.Bytes(context.Background(), cp)
	require.NoError(t, err)
	assert.Equal(t, "<b>frames</b>", string(got))
	_, err = s.BySlug(context.Background(), src.Slug)
	assert.NoError(t, err, "the task page stays")
	_, err = s.PublishCopy(ctxFor("A"), cp)
	assert.ErrorIs(t, err, ErrNotFound, "a public page is not copied again")
}

const xssTitle = `<img src=x onerror=alert(1)>`

func TestPublicRoutes(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	app := answersApp(t, s, map[string]bson.ObjectID{"HERO-1": task})
	taskPage := publish(t, s, task)
	pub, err := s.create(ctxFor("A"), bson.ObjectID{}, "", xssTitle, []byte("<p>x</p>"))
	require.NoError(t, err)

	hx := func(method, path string) (int, string, http.Header) {
		t.Helper()
		req, rerr := http.NewRequest(method, path, nil)
		require.NoError(t, rerr)
		req.Header.Set("HX-Request", "true")
		resp, aerr := app.Test(req)
		require.NoError(t, aerr)
		b := make([]byte, 1<<16)
		n, _ := resp.Body.Read(b) //nolint:errcheck // short test body
		require.NoError(t, resp.Body.Close())
		return resp.StatusCode, string(b[:n]), resp.Header
	}

	st, body, _ := hx(http.MethodGet, "/settings/pages")
	assert.Equal(t, http.StatusOK, st)
	assert.Contains(t, body, "https://iamhero.page/p/"+pub.Slug)
	assert.NotContains(t, body, "/q/"+taskPage.Slug, "task pages are not listed")
	assert.NotContains(t, body, "<img src=x", "a title is escaped")
	assert.Contains(t, body, "&lt;img src=x")

	st, body, _ = hx(http.MethodDelete, "/settings/pages/"+taskPage.ID.Hex())
	assert.Equal(t, http.StatusOK, st, "a page that is not a public one just yields the list")
	assert.NotContains(t, body, "/q/"+taskPage.Slug)
	_, err = s.BySlug(context.Background(), taskPage.Slug)
	require.NoError(t, err, "this route cannot remove a task page")
	st, body, _ = hx(http.MethodDelete, "/settings/pages/000000000000000000000000")
	assert.Equal(t, http.StatusOK, st, "a page that is already gone is not an error: the fresh list is the answer")
	assert.Contains(t, body, pub.Slug)

	st, _, hdr := hx(http.MethodPost, "/settings/pages/copy/"+taskPage.ID.Hex())
	assert.Equal(t, http.StatusNoContent, st)
	assert.Regexp(t, `^/settings/pages\?new=[0-9a-f]{24}$`, hdr.Get("HX-Redirect"))
	st, body, _ = hx(http.MethodGet, hdr.Get("HX-Redirect"))
	assert.Equal(t, http.StatusOK, st)
	assert.Equal(t, 1, strings.Count(body, ">NEW<"), "the copy is marked")
	st, _, _ = hx(http.MethodPost, "/settings/pages/copy/"+pub.ID.Hex())
	assert.Equal(t, http.StatusNotFound, st, "a public page is not copied")

	st, body, _ = hx(http.MethodDelete, "/settings/pages/"+pub.ID.Hex())
	assert.Equal(t, http.StatusOK, st)
	assert.NotContains(t, body, pub.Slug)
	_, err = s.BySlug(context.Background(), pub.Slug)
	assert.ErrorIs(t, err, ErrNotFound)
}

// multiSource serves several pages by slug.
type multiSource struct{ pages map[string]*Page }

func (m multiSource) BySlug(_ context.Context, slug string) (*Page, error) {
	if p, ok := m.pages[slug]; ok {
		return p, nil
	}
	return nil, ErrNotFound
}

func (multiSource) Bytes(context.Context, *Page) ([]byte, error) { return []byte(payloadHTML), nil }

func TestHost_PublicPageGetsTheStripAndNoTaskData(t *testing.T) {
	const pubSlug, taskSlug = "PubPubPubPubPubPubPu12", "TaskTaskTaskTaskTask12"
	app := fiber.New()
	pub := &Page{ID: bson.NewObjectID(), Slug: pubSlug, Kind: KindPublic, Title: "Shared", SHA256: "aa"}
	task := &Page{ID: bson.NewObjectID(), Slug: taskSlug, Kind: KindQuestions, Title: "Task", TaskKey: "HERO-12", SHA256: "bb"}
	Mount(app, HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin},
		multiSource{pages: map[string]*Page{pubSlug: pub, taskSlug: task}}, zap.NewNop())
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
	assert.Contains(t, body, `src="/p/`+pubSlug+`?frame=1"`, "the frame loads the public page")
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

func TestPublic_OpenLinksAreCapped(t *testing.T) {
	s := newSvc(t)
	tid := uniqueTenant()
	for i := 0; i < MaxOpenPublicLinks; i++ {
		_, _, err := s.NewPublicUploadLink(ctxFor(tid), "p")
		require.NoError(t, err)
	}
	_, _, err := s.NewPublicUploadLink(ctxFor(tid), "p")
	assert.ErrorIs(t, err, ErrTooManyLinks)
	_, _, err = s.NewPublicUploadLink(ctxFor(uniqueTenant()), "p")
	assert.NoError(t, err, "the cap is per account")
	_, _, err = s.NewUploadLink(ctxFor(tid), bson.NewObjectID(), "HERO-1", "task link")
	assert.NoError(t, err, "task links are not counted")
}
