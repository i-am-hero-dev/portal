package runnercli

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func tarOf(t *testing.T, h *tar.Header, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	h.Size, h.Mode = int64(len(body)), 0o644
	require.NoError(t, w.WriteHeader(h))
	_, err := w.Write([]byte(body))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	return b.Bytes()
}

func TestUntar_NothingLeavesTheFolder(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "outside")
	for _, name := range []string{"../out", "a/../../out", "./../out", "..", outside} {
		root := t.TempDir()
		dst := filepath.Join(root, "dst")
		require.NoError(t, os.Mkdir(dst, 0o700))
		err := untar(tarOf(t, &tar.Header{Name: name, Typeflag: tar.TypeReg}, "x"), dst)
		require.ErrorContains(t, err, "leaves the snapshot", name)
		left, err := os.ReadDir(root)
		require.NoError(t, err)
		require.Len(t, left, 1, "%s: only dst is there", name)
		require.NoFileExists(t, outside)
	}
}

func TestUntar_LinksAreRefused(t *testing.T) {
	for _, kind := range []byte{tar.TypeSymlink, tar.TypeLink} {
		err := untar(tarOf(t, &tar.Header{Name: "link", Linkname: "/etc", Typeflag: kind}, ""), t.TempDir())
		require.ErrorContains(t, err, "is not a file or folder")
	}
}

func TestUntar_WritesFilesInside(t *testing.T) {
	dst := t.TempDir()
	require.NoError(t, untar(tarOf(t, &tar.Header{Name: "a/../b/run.yaml", Typeflag: tar.TypeReg}, "x"), dst))
	require.FileExists(t, filepath.Join(dst, "b", "run.yaml"))
}
