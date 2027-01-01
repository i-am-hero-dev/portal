package page

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/actor"
)

func renderPanel(t *testing.T, items ...PanelItem) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, Panel(PanelView{TaskID: "t", TaskKey: "DEMO-1", Items: items}).Render(context.Background(), &buf))
	return buf.String()
}

func TestPanelVersions_NewestFirstWithItsOwnTitle(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 0, 0, time.UTC)
	later := at.Add(time.Hour)
	p := &Page{ID: bson.NewObjectID(), Kind: KindQuestions, Version: 4, Title: "Lines", Size: 2048, CreatedAt: at, CreatedBy: actor.Actor{Name: "alice"}, UpdatedAt: &later, UpdatedBy: &actor.Actor{Name: "bob"}}
	assert.Nil(t, panelVersions(p), "earlier versions were not kept: nothing to choose from")

	p.Versions = []Version{{Number: 1, Title: "Draft", Size: 10, At: at, By: actor.Actor{Name: "alice"}}, {Number: 3, Title: "Lines", Size: 10, At: at}}
	assert.Equal(t, []PanelVersion{
		{Number: 4, Author: "bob", Size: "2 KB", When: "2026-03-04 06:06", Newest: true},
		{Number: 3, Author: "an agent", Size: "1 KB", When: "2026-03-04 05:06"},
		{Number: 1, Title: "Draft", Author: "alice", Size: "1 KB", When: "2026-03-04 05:06"},
	}, panelVersions(p))
}

func TestPanel_VersionsFold(t *testing.T) {
	const url = "https://iamhero.page/q/AbCdEfGhIjKlMnOpQrStUv"
	out := renderPanel(t, PanelItem{ID: "p1", Title: "Lines", PublicURL: url, Version: 3, Versions: []PanelVersion{
		{Number: 3, Newest: true}, {Number: 2, Title: hostile, Author: hostile}, {Number: 1},
	}})
	assertNoLiveMarkup(t, out)
	assert.Contains(t, out, ">v3</span>")
	assert.Contains(t, out, "3 versions")
	assert.Equal(t, 1, strings.Count(out, "NEWEST</span>"))
	for _, href := range []string{`href="/t/DEMO-1/pages/p1"`, `href="/t/DEMO-1/pages/p1?v=3"`, `href="/t/DEMO-1/pages/p1?v=2"`, `href="/t/DEMO-1/pages/p1?v=1"`} {
		assert.Contains(t, out, href)
	}
	assert.Equal(t, 1, strings.Count(out, `href="/t/DEMO-1/pages/p1"`), "only the row opens the page for answering")

	out = renderPanel(t, PanelItem{ID: "p1", Title: "Lines", PublicURL: url, Version: 1})
	assert.NotContains(t, out, "pg-vers-")
	assert.NotContains(t, out, ">v1</span>")
}
