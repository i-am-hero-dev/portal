package views

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task/model"
)

// The path, the title and the reason are written by agents or come from a repo.
func TestLinkFile_EscapesWhatItShows(t *testing.T) {
	const evil = `"><img src=x onerror=alert(1)>`
	at := "https://github.com/acme/app/blob/0123456789abcdef0123456789abcdef01234567/"
	links := []model.Link{
		{Kind: model.LinkFile, URL: at + "%22%3E%3Cimg%20src=x%20onerror=alert(1)%3E.png"},
		{Kind: model.LinkFile, URL: at + "b.md", Title: evil},
	}
	keys := model.FileKeys(links)
	require.Len(t, keys, 2)
	d := NewLinkPanelData(&model.Task{ID: bson.NewObjectID(), Links: links}, "alice").WithFiles(map[string]*repofile.File{
		keys[0]: {ID: bson.NewObjectID(), Kind: repofile.KindImage, Path: evil + ".png"},
		keys[1]: {Problem: evil},
	})
	var b strings.Builder
	require.NoError(t, LinkPanel(d).Render(t.Context(), &b))
	assert.NotContains(t, b.String(), "<img src=x")
	assert.Equal(t, 1, strings.Count(b.String(), "<img "))
	assert.Contains(t, b.String(), "<b>not shown</b>")
}

func TestPathTail(t *testing.T) {
	for in, want := range map[string]string{
		"docs/gantt.svg": "docs/gantt.svg",
		"docs/a/very/long/folder/name/that/goes/on/flow.png": "…/folder/name/that/goes/on/flow.png",
		"docs/" + strings.Repeat("a", 60):                    "…/" + strings.Repeat("a", 60),
	} {
		assert.Equal(t, want, pathTail(in))
	}
}
