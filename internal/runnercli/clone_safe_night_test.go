//go:build night

package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFetchOut_UncommittedWorkKeepsTheCloneDirty(t *testing.T) {
	t.Parallel()
	ws, _, dir := cloneFor(t)
	commitIn(t, dir, "agent work")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not committed"), 0o600))
	require.Empty(t, ws.FetchOut(context.Background(), Folders{Repos: []string{dir}}))
	facts, _ := ws.facts(context.Background(), dir)
	require.True(t, facts.Dirty, "fetched, but an untracked file would be lost")
	require.NoError(t, ws.Release(Folders{Repos: []string{dir}}))
	err := ws.Remove(context.Background(), os.Stdout, dir, false)
	require.Error(t, err)
	require.True(t, strings.Contains(err.Error(), "uncommitted"), err.Error())
}
