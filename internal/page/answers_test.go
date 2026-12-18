package page

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/errx"
)

func TestCheckAnswer(t *testing.T) {
	tests := []struct {
		name, field, value string
		want               error
	}{
		{"plain", "line-01", "ok", nil},
		{"empty value clears a field", "line-01", "", nil},
		{"all the id symbols", "q.3:a_b-c", "x", nil},
		{"value at the cap", "f", strings.Repeat("a", MaxValueBytes), nil},
		{"value over the cap", "f", strings.Repeat("a", MaxValueBytes+1), ErrValue},
		{"multibyte value counted in bytes", "f", strings.Repeat("я", MaxValueBytes/2+1), ErrValue},
		{"invalid utf-8", "f", "\xff\xfe", ErrValue},
		{"empty id", "", "x", ErrField},
		{"id starts with a symbol", "-a", "x", ErrField},
		{"id with a space", "a b", "x", ErrField},
		{"id with a slash", "a/b", "x", ErrField},
		{"id with a dollar (mongo operator)", "$set", "x", ErrField},
		{"id too long", strings.Repeat("a", 65), "x", ErrField},
		{"id at the limit", strings.Repeat("a", 64), "x", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.ErrorIs(t, checkAnswer(tt.field, tt.value), tt.want)
		})
	}
}

func publish(t *testing.T, s *Service, task bson.ObjectID) *Page {
	t.Helper()
	p, err := s.create(ctxFor("A"), task, "HERO-1", "p", []byte("<p>"))
	require.NoError(t, err)
	return p
}

func TestSaveAnswer_UpsertsAndLastWriteWins(t *testing.T) {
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
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	docs := make([]any, 0, MaxFields)
	for i := 0; i < MaxFields; i++ {
		docs = append(docs, Answer{TenantID: "A", TaskID: p.TaskID, PageID: p.ID, Version: 1, FieldID: fmt.Sprintf("f%04d", i)})
	}
	_, err := s.answerColl().InsertMany(context.Background(), docs)
	require.NoError(t, err)

	require.ErrorIs(t, s.SaveAnswer(ctxFor("A"), p, "one-too-many", "x"), ErrTooMuch)
	first := docs[0].(Answer).FieldID
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, first, "rewrite"), "an existing field can still be rewritten")

	require.ErrorIs(t, s.SaveAnswer(ctxFor("B"), p, "f", "x"), ErrNotFound, "another tenant cannot write")
	list, err := s.Answers(ctxFor("B"), p)
	require.NoError(t, err)
	assert.Empty(t, list, "another tenant reads nothing")
}

func TestDelete_RemovesAnswers(t *testing.T) {
	s := newSvc(t)
	p := publish(t, s, bson.NewObjectID())
	require.NoError(t, s.SaveAnswer(ctxFor("A"), p, "f", "x"))
	_, err := s.Delete(ctxFor("A"), p.ID.Hex())
	require.NoError(t, err)
	n, err := s.answerColl().CountDocuments(context.Background(), bson.D{{Key: "pageID", Value: p.ID}})
	require.NoError(t, err)
	assert.Zero(t, n)
}

// answersApp serves the answers routes for tenant A with a fixed key -> id map.
func answersApp(t *testing.T, s *Service, tasks map[string]bson.ObjectID) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: func(c fiber.Ctx, err error) error { return c.SendStatus(errx.HTTPStatus(err)) }})
	app.Use(func(c fiber.Ctx) error {
		c.SetContext(ctxFor("A"))
		return c.Next()
	})
	byKey := func(_ context.Context, key string) (bson.ObjectID, error) {
		if id, ok := tasks[key]; ok {
			return id, nil
		}
		return bson.ObjectID{}, errx.NotFound("task not found")
	}
	NewHandler(s, func(context.Context, string) (string, error) { return "HERO-1", nil }, "https://iamhero.page").WithTaskByKey(byKey).RegisterRoutes(app)
	return app
}

func call(t *testing.T, app *fiber.App, method, path, body string) (status int, out string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req)
	require.NoError(t, err)
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp.StatusCode, string(b)
}

func TestAnswersRoutes(t *testing.T) {
	s := newSvc(t)
	task, other := bson.NewObjectID(), bson.NewObjectID()
	p := publish(t, s, task)
	app := answersApp(t, s, map[string]bson.ObjectID{"HERO-1": task, "HERO-2": other})
	url := "/t/HERO-1/pages/" + p.ID.Hex() + "/answers"

	st, _ := call(t, app, http.MethodPost, url, `{"field":"line-01","value":"ok"}`)
	assert.Equal(t, http.StatusNoContent, st)
	st, body := call(t, app, http.MethodGet, url, "")
	assert.Equal(t, http.StatusOK, st)
	var out AnswersOut
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	assert.Equal(t, map[string]string{"line-01": "ok"}, out.Answers)
	assert.Equal(t, p.ID.Hex(), out.PageID)

	// What the page cannot do: bad ids and values, a huge body, another task's page, unknown things.
	for name, tc := range map[string]struct {
		url, body string
		want      int
	}{
		"bad field":            {url, `{"field":"a b","value":"x"}`, http.StatusUnprocessableEntity},
		"operator-like":        {url, `{"field":"$set","value":"x"}`, http.StatusUnprocessableEntity},
		"value over the cap":   {url, `{"field":"f","value":"` + strings.Repeat("a", MaxValueBytes+1) + `"}`, http.StatusUnprocessableEntity},
		"huge body":            {url, `{"field":"f","value":"` + strings.Repeat("a", 1<<20) + `"}`, http.StatusUnprocessableEntity},
		"not json":             {url, `nope`, http.StatusUnprocessableEntity},
		"page of another task": {"/t/HERO-2/pages/" + p.ID.Hex() + "/answers", `{"field":"f","value":"x"}`, http.StatusNotFound},
		"unknown task":         {"/t/NOPE-1/pages/" + p.ID.Hex() + "/answers", `{"field":"f","value":"x"}`, http.StatusNotFound},
		"unknown page":         {"/t/HERO-1/pages/000000000000000000000000/answers", `{"field":"f","value":"x"}`, http.StatusNotFound},
		"bad page id":          {"/t/HERO-1/pages/zzz/answers", `{"field":"f","value":"x"}`, http.StatusNotFound},
	} {
		got, _ := call(t, app, http.MethodPost, tc.url, tc.body)
		assert.Equal(t, tc.want, got, name)
	}
	st, _ = call(t, app, http.MethodGet, "/t/HERO-2/pages/"+p.ID.Hex()+"/answers", "")
	assert.Equal(t, http.StatusNotFound, st, "another task's page cannot be read either")
}
