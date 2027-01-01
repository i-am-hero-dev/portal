package runnercli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runnercli/mocks"
)

// gotFiles is what an Uploader mock was given.
type gotFiles struct {
	mu    sync.Mutex
	names []string
	data  map[string]string
}

func (g *gotFiles) mock(t *testing.T) *mocks.Uploader {
	t.Helper()
	m := mocks.NewUploader(t)
	m.EXPECT().AttachFile(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(g.attach).Maybe()
	return m
}

func (g *gotFiles) attach(_ context.Context, _, name string, data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.names = append(g.names, name)
	if g.data == nil {
		g.data = map[string]string{}
	}
	g.data[name] = string(data)
	return nil
}

func TestUploadResults_NeverReadsOutsideTheFolder(t *testing.T) {
	dir, host := t.TempDir(), t.TempDir()
	secret := filepath.Join(host, "id_rsa")
	require.NoError(t, os.WriteFile(secret, []byte("PRIVATE KEY"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ok.txt"), []byte("result"), 0o600))
	require.NoError(t, os.Symlink(secret, filepath.Join(dir, "key.txt")))
	locked := filepath.Join(dir, "locked")
	require.NoError(t, os.Mkdir(locked, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(locked, "x.txt"), []byte("x"), 0o600))
	require.NoError(t, os.Chmod(locked, 0))
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })

	hub := &gotFiles{}
	_ = uploadResults(context.Background(), hub.mock(t), "r1", dir)
	want := []string{"ok.txt"}
	if os.Geteuid() == 0 {
		// root reads a mode-0 folder anyway (the verify container runs as
		// root), so only the symlink part of the test holds there.
		want = []string{"x.txt", "ok.txt"}
	}
	require.ElementsMatch(t, want, hub.names, "the symlink is not a regular file; the locked folder is skipped, not fatal")
	for _, v := range hub.data {
		require.NotContains(t, v, "PRIVATE KEY")
	}
}

func TestUploadResults_TriesAtMostThirty(t *testing.T) {
	dir := t.TempDir()
	for i := range 50 {
		require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d.txt", i)), []byte("x"), 0o600))
	}
	hub := &gotFiles{}
	errs := uploadResults(context.Background(), hub.mock(t), "r1", dir)
	require.Len(t, hub.names, maxResultTries)
	require.NotEmpty(t, errs, "the cut is logged")
}
