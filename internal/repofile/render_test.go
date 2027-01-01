package repofile_test

import (
	"context"
	"html/template"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/task/model"
)

// rendered syncs a task that links these files and returns what was saved.
func rendered(t *testing.T, content map[string]string, paths ...string) map[string]*repofile.File {
	t.Helper()
	links := make([]model.Link, 0, len(paths))
	for _, p := range paths {
		links = append(links, link(p))
	}
	w := newWorld(t, links...)
	w.found()
	w.serves(content).Times(len(paths))
	files, save := w.saved()
	save.Times(len(paths))
	w.keeps(2)
	w.nothingStored(1)
	require.NoError(t, w.a.Sync(context.Background(), w.in))
	return files
}

// A document over 64 KB is still shown: its start, and it says so.
func TestRender_LongDocument(t *testing.T) {
	line := strings.Repeat("слово ", 10) + "\n\n"
	doc := "# Plan\n\n" + strings.Repeat(line, 65<<10/len(line)) + "the last line\n"
	require.Greater(t, len(doc), 64<<10)
	require.Less(t, len(doc), 66<<10)
	files := rendered(t, map[string]string{"a.md": doc, "short.md": "# hi"}, "a.md", "short.md")
	f := files["a.md"]
	require.Equal(t, repofile.KindMarkdown, f.Kind)
	assert.Equal(t, len(doc), f.Size)
	assert.LessOrEqual(t, f.Shown, 64<<10)
	assert.Greater(t, f.Shown, 63<<10)
	assert.Equal(t, byte('\n'), doc[f.Shown-1], "cut between lines")
	assert.Contains(t, f.HTML, "<h3>Plan</h3>")
	assert.NotContains(t, f.HTML, "the last line")

	page := shown(t, f)
	assert.Contains(t, page, "Preview")
	assert.Contains(t, page, "Cut here")
	assert.Equal(t, 2, strings.Count(page, "https://github.com/Acme/app/blob/"+sha+"/a.md"), "the rest is a click away, above and below")
	assert.Zero(t, files["short.md"].Shown)
	assert.NotContains(t, shown(t, files["short.md"]), "Cut here")
}

func shown(t *testing.T, f *repofile.File) string {
	t.Helper()
	var b strings.Builder
	require.NoError(t, repofile.Markdown(f, template.HTML(f.HTML)).Render(context.Background(), &b)) //nolint:gosec // made by render
	return b.String()
}

// A small source may become too much HTML: less of it is shown, and nothing of
// one that is too much from its first lines.
func TestRender_TooMuchHTML(t *testing.T) {
	table := "|" + strings.Repeat("a|", 100) + "\n|" + strings.Repeat("-|", 100) + "\n" + strings.Repeat("|x|\n", 10_000)
	bomb := strings.Repeat("|", 500) + strings.Repeat("\n", 1000)
	files := rendered(t, map[string]string{"table.md": table, "bomb.md": bomb}, "table.md", "bomb.md")
	f := files["table.md"]
	assert.Equal(t, repofile.KindMarkdown, f.Kind)
	assert.Positive(t, f.Shown)
	assert.Less(t, f.Shown, len(table))
	assert.LessOrEqual(t, len(f.HTML), repofile.MaxHTML)
	assert.Contains(t, f.HTML, "<table>")
	assert.Equal(t, repofile.KindOther, files["bomb.md"].Kind)
	assert.Empty(t, files["bomb.md"].HTML)
	assert.Zero(t, files["bomb.md"].Shown)
}
