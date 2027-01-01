//go:build integration

package storage_test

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

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/dockertool"
)

// uniqueTenant keeps a test's public pages apart from every other test's: the
// public cap counts per tenant.
func uniqueTenant() string { return "pub-" + bson.NewObjectID().Hex() }

func publishPublic(t *testing.T, s *bench, tid, title, html string) *page.Page {
	t.Helper()
	tok, _, err := s.NewPublicUploadLink(ctxFor(tid), title)
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "page.html", []byte(html))
	require.NoError(t, err)
	return p
}

func TestPublic_CreateCarriesNoTask(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Demo", "<h1>hi</h1>")
	tok, _, err := s.NewUploadLink(ctxFor(tid), bson.NewObjectID(), "DEMO-1", "of a task")
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "page.html", []byte("<p>of a task</p>"))
	require.NoError(t, err)
	assert.Equal(t, page.KindPublic, p.Kind)
	assert.True(t, p.TaskID.IsZero())
	assert.Empty(t, p.TaskKey)
	assert.Equal(t, "https://iamhero.page/p/"+p.Slug, page.PublicURL("https://iamhero.page", p))

	list, err := s.ListPublic(ctxFor(tid))
	require.NoError(t, err)
	require.Len(t, list, 1, "the page of a task is not public")
	assert.Equal(t, p.ID, list[0].ID)
	other, err := s.ListPublic(ctxFor(uniqueTenant()))
	require.NoError(t, err)
	assert.Empty(t, other, "another account sees none")
	_, err = s.List(ctxFor(tid), bson.ObjectID{})
	assert.ErrorIs(t, err, page.ErrNotFound, "a public page is never listed as a task's")
}

func TestPublic_CapPerAccount(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	docs := make([]any, 0, page.MaxPublic)
	for i := 0; i < page.MaxPublic; i++ {
		docs = append(docs, page.Page{ID: bson.NewObjectID(), TenantID: tid, Kind: page.KindPublic, Slug: newSlug()})
	}
	_, err := s.coll().InsertMany(context.Background(), docs)
	require.NoError(t, err)
	tok, _, err := s.NewPublicUploadLink(ctxFor(tid), "one too many")
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "p.html", []byte("<p>"))
	assert.ErrorIs(t, err, page.ErrTooManyP)
}

func TestPublic_UnpublishedAddressIsGone(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Demo", "<p>")
	_, err := s.Delete(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	_, err = s.BySlug(context.Background(), p.Slug)
	assert.ErrorIs(t, err, page.ErrNotFound)

	// A browser cannot tell it from an address that never existed.
	app := fiber.New()
	page.Mount(app, page.HostConfig{Host: "iamhero.page", PagesOrigin: testPagesOrigin, HubOrigin: testHubOrigin}, s.Service, zap.NewNop())
	html := map[string]string{"Accept": "text/html"}
	gone, body := get(t, app, "iamhero.page", "/p/"+p.Slug, html)
	never, other := get(t, app, "iamhero.page", "/p/"+newSlug(), html)
	assert.Equal(t, http.StatusNotFound, gone.StatusCode)
	assert.Equal(t, http.StatusNotFound, never.StatusCode)
	assert.Contains(t, body, "This page is not here")
	assert.Equal(t, other, body)
}

func TestPublic_GetPublicRefusesTaskPages(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	tp := publish(t, s, bson.NewObjectID())
	_, err := s.GetPublic(ctxFor("A"), tp.ID.Hex())
	assert.ErrorIs(t, err, page.ErrNotFound)
	pub := publishPublic(t, s, tid, "Demo", "<p>")
	_, err = s.GetPublic(ctxFor(uniqueTenant()), pub.ID.Hex())
	assert.ErrorIs(t, err, page.ErrNotFound, "another account cannot load it")
}

func TestPublic_PublishCopy(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task := bson.NewObjectID()
	src, err := s.create(ctxFor("A"), task, "HERO-9", "Frames", []byte("<b>frames</b>"))
	require.NoError(t, err)
	cp, err := s.PublishCopy(ctxFor("A"), src)
	require.NoError(t, err)
	assert.Equal(t, page.KindPublic, cp.Kind)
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
	assert.ErrorIs(t, err, page.ErrNotFound, "a public page is not copied again")
}

const xssTitle = `<img src=x onerror=alert(1)>`

func TestPublicRoutes(t *testing.T) {
	t.Parallel()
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
		resp, aerr := app.Test(req, dockertool.RequestLimit)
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
	assert.ErrorIs(t, err, page.ErrNotFound)
}

func TestPublic_OpenLinksAreCapped(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	for i := 0; i < page.MaxOpenPublicLinks; i++ {
		_, _, err := s.NewPublicUploadLink(ctxFor(tid), "p")
		require.NoError(t, err)
	}
	_, _, err := s.NewPublicUploadLink(ctxFor(tid), "p")
	assert.ErrorIs(t, err, page.ErrTooManyLinks)
	_, _, err = s.NewPublicUploadLink(ctxFor(uniqueTenant()), "p")
	assert.NoError(t, err, "the cap is per account")
	_, _, err = s.NewUploadLink(ctxFor(tid), bson.NewObjectID(), "HERO-1", "task link")
	assert.NoError(t, err, "task links are not counted")
}
