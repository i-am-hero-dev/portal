//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
	"iamhero.dev/pkg/errx"
)

// taskPage publishes a page on a task of tid.
func taskPage(t *testing.T, s *bench, tid string, task bson.ObjectID, html string) *page.Page {
	t.Helper()
	tok, _, err := s.NewUploadLink(ctxFor(tid), task, "DEMO-1", "Lines")
	require.NoError(t, err)
	p, err := s.CreateWithLink(context.Background(), tok, "p.html", []byte(html))
	require.NoError(t, err)
	return p
}

func TestVersions_OldOneStaysReadable(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid, task := uniqueTenant(), bson.NewObjectID()
	p := taskPage(t, s, tid, task, `<i data-field="budget">first</i>`)
	require.NoError(t, s.SaveAnswer(ctxFor(tid), p, "budget", "10"))
	got, err := replaceWith(t, s, tid, p, "Fixed", `<i data-field="budget">second one</i>`)
	require.NoError(t, err)
	assert.Equal(t, p.Slug, got.Slug)

	cur, err := s.Get(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	all := cur.AllVersions()
	require.Len(t, all, 2)
	assert.Equal(t, []int{1, 2}, []int{all[0].Number, all[1].Number})
	assert.Equal(t, "Lines", all[0].Title)
	assert.WithinDuration(t, p.CreatedAt, all[0].At, time.Millisecond)

	old, err := cur.At(1)
	require.NoError(t, err)
	data, err := s.Bytes(context.Background(), old)
	require.NoError(t, err)
	assert.Equal(t, `<i data-field="budget">first</i>`, string(data))
	assert.True(t, old.Old)
	assert.False(t, cur.Old, "At gives a copy")
	set, err := s.AnswerSet(ctxFor(tid), cur)
	require.NoError(t, err)
	require.Len(t, set.Answers, 1)
	assert.Equal(t, 1, set.Answers[0].From, "a carried answer says where it was given")

	for _, n := range []int{-1, 3, 99} {
		_, err = cur.At(n)
		assert.Equal(t, http.StatusNotFound, errx.HTTPStatus(err))
		assert.ErrorContains(t, err, "it has 1, 2")
	}

	used, err := s.StorageUsed(ctxFor(tid), []string{tid})
	require.NoError(t, err)
	assert.Equal(t, int64(p.Size+got.Size), used, "both versions count")

	_, err = s.Delete(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	for _, v := range all {
		_, err = s.blobs.Get(context.Background(), v.StorageKey)
		assert.ErrorIs(t, err, page.ErrNotFound, "version %d is gone with the page", v.Number)
	}
}

func TestVersions_TwentyAtMost(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	p := taskPage(t, s, tid, bson.NewObjectID(), "<p>1</p>")
	link, _, err := s.NewReplaceLink(ctxFor(tid), p, "") // taken while there was room
	require.NoError(t, err)
	full := make([]page.Version, page.MaxVersions-1)
	for i := range full {
		full[i] = page.Version{Number: i + 1, StorageKey: fmt.Sprintf("pages/x/%d.html", i+1)}
	}
	_, err = s.coll().UpdateByID(context.Background(), p.ID, bson.D{{Key: "$set", Value: bson.D{
		{Key: "versions", Value: full}, {Key: "version", Value: page.MaxVersions}, {Key: "versionSeq", Value: page.MaxVersions},
	}}})
	require.NoError(t, err)

	cur, err := s.Get(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	_, _, err = s.NewReplaceLink(ctxFor(tid), cur, "")
	require.ErrorIs(t, err, page.ErrTooManyVersions)
	assert.Contains(t, err.Error(), "at most 20 versions")
	_, err = s.CreateWithLink(context.Background(), link, "p.html", []byte("<p>21</p>"))
	require.ErrorIs(t, err, page.ErrTooManyVersions, "also through a link taken earlier")
	again, err := s.Get(ctxFor(tid), p.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, page.MaxVersions, again.Version)
}

func TestVersions_PublicPageKeepsNone(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	tid := uniqueTenant()
	p := publishPublic(t, s, tid, "Guide", "<h1>v1</h1>")
	got, err := replaceWith(t, s, tid, p, "", "<h1>v2</h1>")
	require.NoError(t, err)
	assert.Len(t, got.AllVersions(), 1)
	_, err = got.At(1)
	assert.Equal(t, http.StatusNotFound, errx.HTTPStatus(err))
}

func TestVersions_Routes(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task := bson.NewObjectID()
	p := taskPage(t, s, "A", task, `<i data-field="budget"></i>`)
	app := answersApp(t, s, map[string]bson.ObjectID{"HERO-1": task})
	at := "/t/HERO-1/pages/" + p.ID.Hex()
	st, _ := call(t, app, http.MethodPost, at+"/answers", `{"field":"budget","value":"10","version":1}`)
	require.Equal(t, http.StatusNoContent, st)
	_, err := replaceWith(t, s, "A", p, "", `<i data-field="price"></i>`)
	require.NoError(t, err)

	// The stale tab: refused, and the first answer is not lost.
	st, _ = call(t, app, http.MethodPost, at+"/answers", `{"field":"budget","value":"99","version":1}`)
	assert.Equal(t, http.StatusConflict, st)
	st, body := call(t, app, http.MethodGet, at+"/answers?v=1", "")
	assert.Equal(t, http.StatusOK, st)
	assert.Contains(t, body, `"budget":"10"`)
	assert.Contains(t, body, `"version":1`)

	// The newest one asked for by its number is only read, as every version.
	st, body = call(t, app, http.MethodGet, at+"?v=2", "")
	assert.Equal(t, http.StatusOK, st)
	assert.Contains(t, body, "Version 2 of 2, read-only")
	assert.Contains(t, body, "data-page-old")
	assert.Contains(t, body, "v=2&amp;sha=", "the frame stays on this version when the page is replaced")
	st, body = call(t, app, http.MethodGet, at, "")
	assert.Equal(t, http.StatusOK, st)
	assert.NotContains(t, body, "read-only.")
	assert.NotContains(t, body, "data-page-old")

	st, body = call(t, app, http.MethodGet, at+"?v=1", "")
	assert.Equal(t, http.StatusOK, st)
	assert.Contains(t, body, "data-page-old")
	assert.Contains(t, body, `href="`+at+`"`, "a link to the newest")
	assert.Contains(t, body, "&amp;v=1&amp;")
	_, body = call(t, app, http.MethodGet, at, "")
	assert.NotContains(t, body, "data-page-old")
	for _, v := range []string{"3", "0", "-1", "x", "1.0"} {
		st, _ = call(t, app, http.MethodGet, at+"?v="+v, "")
		assert.Equal(t, http.StatusNotFound, st, v)
		st, _ = call(t, app, http.MethodGet, at+"/answers?v="+v, "")
		assert.Equal(t, http.StatusNotFound, st, v)
	}

	for name, tc := range map[string]struct {
		body string
		want int
	}{
		"good":             {`{"version":2,"fields":["price"]}`, http.StatusNoContent},
		"replaced version": {`{"version":1,"fields":["price"]}`, http.StatusConflict},
		"none":             {`{"version":2,"fields":[]}`, http.StatusUnprocessableEntity},
		"operator-like":    {`{"version":2,"fields":["$set"]}`, http.StatusUnprocessableEntity},
		"not json":         {`nope`, http.StatusUnprocessableEntity},
	} {
		st, _ = call(t, app, http.MethodPost, at+"/fields", tc.body)
		assert.Equal(t, tc.want, st, name)
	}
}
