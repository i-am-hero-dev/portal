//go:build integration

package storage_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/page"
)

func publish(t *testing.T, s *bench, task bson.ObjectID) *page.Page {
	t.Helper()
	p, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
	require.NoError(t, err)
	return p
}

func TestSaveAnswer_UpsertsAndLastWriteWins(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "line-01", "first"))
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "line-01", "second"))
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "line-02", "x"))

	list, err := s.Answers(ctxFor("A"), p)
	require.NoError(t, err)
	got := map[string]string{}
	for _, a := range list {
		got[a.FieldID] = a.Value
		assert.Equal(t, "bot", a.By.Name)
		assert.Equal(t, 1, a.Version)
	}
	assert.Equal(t, map[string]string{"line-01": "second", "line-02": "x"}, got)
	n, err := s.CountAnswers(ctxFor("A"), p)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
}

func TestSaveAnswer_FieldCapAndTenant(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	docs := make([]any, 0, page.MaxFields)
	for i := 0; i < page.MaxFields; i++ {
		docs = append(docs, page.Answer{TenantID: "A", TaskID: p.TaskID, PageID: p.ID, Version: 1, FieldID: fmt.Sprintf("f%04d", i)})
	}
	_, err := s.answerColl().InsertMany(context.Background(), docs)
	require.NoError(t, err)

	require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), p, "one-too-many", "x"), page.ErrTooMuch)
	first := docs[0].(page.Answer).FieldID
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, first, "rewrite"), "an existing field can still be rewritten")

	require.ErrorIs(t, s.SaveAnswer(ctxFor("B"), p, "f", "x"), page.ErrNotFound, "another tenant cannot write")
	list, err := s.Answers(ctxFor("B"), p)
	require.NoError(t, err)
	assert.Empty(t, list, "another tenant reads nothing")
}

func TestDelete_RemovesAnswers(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f", "x"))
	_, err := s.Delete(ctxFor("A"), p.ID.Hex())
	require.NoError(t, err)
	n, err := s.answerColl().CountDocuments(context.Background(), bson.D{{Key: "pageID", Value: p.ID}})
	require.NoError(t, err)
	assert.Zero(t, n)
}

func TestAnswersRoutes(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task, other := bson.NewObjectID(), bson.NewObjectID()
	p := publish(t, s, task)
	app := answersApp(t, s, map[string]bson.ObjectID{"HERO-1": task, "HERO-2": other})
	url := "/t/HERO-1/pages/" + p.ID.Hex() + "/answers"

	st, _ := call(t, app, http.MethodPost, url, `{"field":"line-01","value":"ok","version":1}`)
	assert.Equal(t, http.StatusNoContent, st)
	st, body := call(t, app, http.MethodGet, url, "")
	assert.Equal(t, http.StatusOK, st)
	var out page.AnswersOut
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	assert.Equal(t, map[string]string{"line-01": "ok"}, out.Answers)
	assert.Equal(t, p.ID.Hex(), out.PageID)

	// What the page cannot do: bad ids and values, a huge body, another task's page, unknown things.
	for name, tc := range map[string]struct {
		url, body string
		want      int
	}{
		"bad field":            {url, `{"field":"a b","value":"x","version":1}`, http.StatusUnprocessableEntity},
		"operator-like":        {url, `{"field":"$set","value":"x","version":1}`, http.StatusUnprocessableEntity},
		"value over the cap":   {url, `{"field":"f","value":"` + strings.Repeat("a", page.MaxValueBytes+1) + `","version":1}`, http.StatusUnprocessableEntity},
		"huge body":            {url, `{"field":"f","value":"` + strings.Repeat("a", 1<<20) + `"}`, http.StatusUnprocessableEntity},
		"no version":           {url, `{"field":"f","value":"x"}`, http.StatusConflict},
		"replaced version":     {url, `{"field":"f","value":"x","version":2}`, http.StatusConflict},
		"not json":             {url, `nope`, http.StatusUnprocessableEntity},
		"page of another task": {"/t/HERO-2/pages/" + p.ID.Hex() + "/answers", `{"field":"f","value":"x","version":1}`, http.StatusNotFound},
		"unknown task":         {"/t/NOPE-1/pages/" + p.ID.Hex() + "/answers", `{"field":"f","value":"x","version":1}`, http.StatusNotFound},
		"unknown page":         {"/t/HERO-1/pages/000000000000000000000000/answers", `{"field":"f","value":"x","version":1}`, http.StatusNotFound},
		"bad page id":          {"/t/HERO-1/pages/zzz/answers", `{"field":"f","value":"x","version":1}`, http.StatusNotFound},
	} {
		got, _ := call(t, app, http.MethodPost, tc.url, tc.body)
		assert.Equal(t, tc.want, got, name)
	}
	st, _ = call(t, app, http.MethodGet, "/t/HERO-2/pages/"+p.ID.Hex()+"/answers", "")
	assert.Equal(t, http.StatusNotFound, st, "another task's page cannot be read either")
}
