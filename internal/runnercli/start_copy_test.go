package runnercli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// A start without a folder works in the task's own copy and keeps its text.
func TestStartWithoutAFolder(t *testing.T) {
	r := &proto.Run{ID: runA, Mode: model.ModeAuto, TaskKey: "DEMO-1", Title: "the title", Repos: []string{"alice/portal"}, Start: &proto.Start{Prompt: "go on with the import"}}
	require.False(t, r.InFolder())
	require.True(t, worksInCopy(r, "/data/runs/DEMO-1/portal"))
	require.True(t, worksForResult(r))
	require.Equal(t, "go on with the import", firstMessage(r))

	r.Mode = model.ModeHandsOn
	text := (&HandsOn{Run: r, Folder: "/data/runs/DEMO-1/portal", Note: "\nmerge first"}).prompt()
	require.Contains(t, text, "git worktree on branch hero/DEMO-1")
	require.Contains(t, text, "\nmerge first")
	require.Contains(t, text, "go on with the import")
	r.Start.Folder = "/srv/import"
	require.Equal(t, "go on with the import", (&HandsOn{Run: r, Note: "x"}).prompt())
}

func TestStatus_NamesTheBoundCheckouts(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	link := filepath.Join(root, "link")
	dir := filepath.Join(root, "shop")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.Symlink(dir, link))
	cfg := &Config{Repos: map[string]string{"acme/site": "/srv/site/", "acme/shop": link}}
	require.Equal(t, []model.Checkout{{Repo: "acme/shop", Folder: link}, {Repo: "acme/shop", Folder: dir}, {Repo: "acme/site", Folder: "/srv/site"}}, cfg.checkouts())
}
