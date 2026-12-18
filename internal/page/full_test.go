package page

import (
	"bytes"
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// The task page's ↗ OPEN must lead to a view that saves answers (the hub,
// where pages.js runs), never to the read-only address on the pages host:
// the owner once filled in a whole page there and nothing was saved.
func TestPanel_OpenLeadsToTheFullViewThatSaves(t *testing.T) {
	var buf bytes.Buffer
	v := PanelView{TaskID: "6b226bd92d7ea51376951681", TaskKey: "HERO-7", Items: []PanelItem{{
		ID: "6b226bd92d7ea51376951682", Title: "t", PublicURL: "https://iamhero.page/q/AbCdEfGhIjKlMnOpQrStUv",
	}}}
	require.NoError(t, Panel(v).Render(context.Background(), &buf))
	out := buf.String()
	assert.Contains(t, out, `href="/t/HERO-7/pages/6b226bd92d7ea51376951682"`)
	assert.NotContains(t, out, `href="https://iamhero.page/q/`, "OPEN no longer points at the read-only address")
	assert.Contains(t, out, "https://iamhero.page/q/AbCdEfGhIjKlMnOpQrStUv", "COPY still copies the shareable address")
}

func TestFull_FrameCarriesTheTaskAndEscapesTheTitle(t *testing.T) {
	var buf bytes.Buffer
	v := FullView{Title: hostile, TaskKey: "HERO-7", PageID: "6b226bd92d7ea51376951682", Src: "https://iamhero.page/q/AbCdEfGhIjKlMnOpQrStUv"}
	require.NoError(t, Full(v).Render(context.Background(), &buf))
	out := buf.String()
	assertNoLiveMarkup(t, out)
	assert.Contains(t, out, "data-page-frame")
	assert.Contains(t, out, `data-task-key="HERO-7"`)
	assert.Contains(t, out, `data-page-id="6b226bd92d7ea51376951682"`)
	assert.Contains(t, out, `href="/t/HERO-7"`)
	assert.Contains(t, out, "/static/js/pages.js", "the hub layout loads the answers bridge")
}

func TestFullRoute(t *testing.T) {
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
