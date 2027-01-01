//go:build integration

package storage_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestFullRoute(t *testing.T) {
	t.Parallel()
	s := newSvc(t)
	task, other := bson.NewObjectID(), bson.NewObjectID()
	p := publish(t, s, task)
	app := answersApp(t, s, map[string]bson.ObjectID{"HERO-1": task, "HERO-2": other})

	st, body := call(t, app, http.MethodGet, "/t/HERO-1/pages/"+p.ID.Hex(), "")
	assert.Equal(t, http.StatusOK, st)
	assert.Contains(t, body, `data-page-id="`+p.ID.Hex()+`"`)

	st, _ = call(t, app, http.MethodGet, "/t/HERO-2/pages/"+p.ID.Hex(), "")
	assert.Equal(t, http.StatusNotFound, st, "a page of another task is not shown")
	st, _ = call(t, app, http.MethodGet, "/t/HERO-1/pages/zzz", "")
	assert.Equal(t, http.StatusNotFound, st)
}
