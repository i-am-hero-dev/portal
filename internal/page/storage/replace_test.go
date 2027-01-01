//go:build integration

package storage_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/dockertool"
)

// replaceWith asks for a replace link of p and uploads html through it.
func replaceWith(t *testing.T, s *bench, tid string, p *page.Page, title, html string) (*page.Page, error) {
	t.Helper()
	tok, _, err := s.NewReplaceLink(ctxFor(tid), p, title)
	require.NoError(t, err)
	return s.CreateWithLink(context.Background(), tok, "new.html", []byte(html))
}

func TestReplace_PublicPageKeepsIDAndAddress(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Guide", "<h1>v1</h1>")

	got, err := replaceWith(t, s, tid, p, "", "<h1>v2</h1>")
	require.NoError(t, err)
	assert.Equal(t, p.ID, got.ID)
	assert.Equal(t, p.Slug, got.Slug, "the address already sent out stays the same")
	assert.Equal(t, 2, got.Version)
	assert.Equal(t, "Guide", got.Title, "an empty title keeps the page's title")
	require.NotNil(t, got.UpdatedAt)

	served, err := s.BySlug(context.Background(), p.Slug)
	require.NoError(t, err)
	data, err := s.Bytes(context.Background(), served)
	require.NoError(t, err)
	assert.Equal(t, "<h1>v2</h1>", string(data))
	assert.NotEqual(t, p.SHA256, served.SHA256, "a new ETag, so a reload shows the new content")

	list, err := s.ListPublic(ctxFor(tid))
	require.NoError(t, err)
	assert.Len(t, list, 1, "a replace does not add a page")
	_, err = s.blobs.Get(context.Background(), p.StorageKey)
	assert.ErrorIs(t, err, page.ErrNotFound, "the old bytes are deleted")
}

func TestReplace_TaskPageCarriesAnswersOfFieldsStillThere(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	task := bson.NewObjectID()
	tok, _, err := s.NewUploadLink(ctxFor(tid), task, "DEMO-1", "Lines")
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "p.html",
		[]byte(`<input data-field="line-01"><input data-field="line-02">`))
	require.NoError(t, err)
	require.NoError(t, s.SaveAnswer(ctxFor(tid), p, "line-01", "keep"))
	require.NoError(t, s.SaveAnswer(ctxFor(tid), p, "line-02", "gone"))

	// line-02 is gone from the new page; line-03 is built by a script.
	got, err := replaceWith(t, s, tid, p, "Lines, fixed",
		`<input data-field="line-01"><script>add('line-03')</script>`)
	require.NoError(t, err)
	assert.Equal(t, "Lines, fixed", got.Title)

	now, err := s.Answers(ctxFor(tid), got)
	require.NoError(t, err)
	require.Len(t, now, 1)
	assert.Equal(t, "line-01", now[0].FieldID)
	assert.Equal(t, "keep", now[0].Value)

	archived, err := s.Answers(ctxFor(tid), p)
	require.NoError(t, err)
	assert.Len(t, archived, 2, "the answers of version 1 stay as its archive")

	require.NoError(t, s.SaveAnswer(ctxFor(tid), got, "line-03", "new"))
	pages, err := s.List(ctxFor(tid), task)
	require.NoError(t, err)
	require.Len(t, pages, 1, "still one page on the task")
}

func TestReplace_RefusesAnotherTasksOrSwitchedOffPage(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	pub := publishPublic(t, s, tid, "Pub", "<p>x</p>")

	// A link of a task naming a public page (or another task's page).
	tok, _, err := s.NewReplaceLink(ctxFor(tid), &page.Page{ID: pub.ID, TaskID: bson.NewObjectID(), TaskKey: "DEMO-2", Kind: pub.Kind}, "")
	require.NoError(t, err)
	_, err = s.CreateWithLink(context.Background(), tok, "x.html", []byte("<p>y</p>"))
	assert.ErrorIs(t, err, page.ErrReplaceKind)

	// A page of another account is not found.
	_, err = replaceWith(t, s, uniqueTenant(), pub, "", "<p>z</p>")
	assert.ErrorIs(t, err, page.ErrNotFound)

	_, err = s.DisablePage(context.Background(), pub.Slug, "test")
	require.NoError(t, err)
	off, err := s.Get(ctxFor(tid), pub.ID.Hex())
	require.NoError(t, err)
	_, _, err = s.NewReplaceLink(ctxFor(tid), off, "")
	assert.ErrorIs(t, err, page.ErrReplaceOff)
}

func TestReplace_LoserOfARaceLeavesTheWinnerIntact(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	task := bson.NewObjectID()
	tok, _, err := s.NewUploadLink(ctxFor(tid), task, "DEMO-3", "Race")
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "p.html", []byte(`<i data-field="a"></i>`))
	require.NoError(t, err)
	require.NoError(t, s.SaveAnswer(ctxFor(tid), p, "a", "1"))

	// The loser read version 1; the winner switches before the loser takes the lock.
	var won *page.Page
	ses := before(t, s, "insert", "pageLocks", func() {
		var werr error
		won, werr = replaceWith(t, s, tid, p, "", `<i data-field="a"></i> v2`)
		require.NoError(t, werr)
	})
	_, err = replaceWith(t, s.on(ses), tid, p, "", `<i data-field="a"></i> lost`)
	assert.ErrorIs(t, err, page.ErrReplaceRace)

	cur, err := s.Get(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, won.StorageKey, cur.StorageKey)
	ans, err := s.Answers(ctxFor(tid), cur)
	require.NoError(t, err)
	require.Len(t, ans, 1, "the winner's carried answer survives the loser")
}

// The upload route answers a replace with 200, the same url and the new
// version, so an agent's curl shows at once that no new page was made.
func TestReplace_UploadRouteAnswersSameURL(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Guide", "<h1>v1</h1>")
	app := errorApp()
	page.NewHandler(s.Service, func(context.Context, string) (string, error) { return "", nil }, "https://iamhero.page").RegisterPublicRoutes(app)

	tok, _, err := s.NewReplaceLink(ctxFor(tid), p, "")
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/page-uploads/"+tok+"?name=g.html", strings.NewReader("<h1>v2</h1>"))
	resp, err := app.Test(req, dockertool.RequestLimit)
	require.NoError(t, err)
	var out page.UploadOut
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&out))
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, p.ID.Hex(), out.PageID)
	assert.Equal(t, "https://iamhero.page/p/"+p.Slug, out.URL)
	assert.Equal(t, 2, out.Version)
}
